// 在线支付的订单业务层：建单、查单同步、回调入账。
//
// 安全边界（真金白银，改这个文件前先读完全段）：
//
//  1. **不信回调体里的任何金额**。回调只当「通知」——收到后必须服务端主动
//     调 /api/v1/pay/query，以平台返回的 PAID + amount 为准。理由是回调是
//     外部输入，而平台查单接口是我们主动发起的、且带签名（平台侧验签）。
//     文档也写死了「只有 PAID 才代表钱到账」。
//  2. **幂等靠唯一索引 + 带状态条件的 UPDATE**，不靠应用层 if。
//     pay_orders.out_trade_no 是唯一键，入账前执行
//     UPDATE ... SET status='PAID' WHERE out_trade_no=? AND status='CREATED'，
//     只有影响行数 == 1 才真正加钱。重复回调时第二次 UPDATE 影响 0 行，
//     于是不会重复发货。并发下这个判据依然成立，if 判断则不成立。
//  3. **金额必须完全相等**。回调体里的 amount 是「元」字符串，查单返回的是
//     「分」整数，两者都要换算成我方订单的分再比，不等就拒绝并记日志。
//  4. 验签走 SignEqual（crypto/subtle 常量时间比较），不用 ==。
//
// 入账只走「充值余额」这一条路：复用 levels.go 的 BalanceAdjust，不自己
// 拼 UPDATE users，避免绕过赠送批次结算、流水与资金审计账本。
package app

import (
	"crypto/rand"
	"encoding/hex"
	"strings"
	"time"
)

// NewOutTradeNo 生成我方订单号
//
// 形状：YQ + 年月日时分秒（14）+ 12 位随机十六进制 = 28 字符（< varchar(64)）。
// 为什么不用自增 id：订单号会出现在二维码内容与回调里，自增 id 会泄露
// 「这个站今天成交了多少单」这类经营数据，也方便被顺序探测。
// 时间前缀保留是为了排障时肉眼可读（「这单是哪天的」）。
func NewOutTradeNo() (string, error) {
	b := make([]byte, 6)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return "YQ" + time.Now().Format("20060102150405") + strings.ToUpper(hex.EncodeToString(b)), nil
}

// CreatePayOrder 建单：先落库（CREATED）再调平台，返回二维码内容
//
// 为什么先落库：平台下单成功后才有 pay_url，但「我方单号」必须先存在——
// 否则平台回调回来时我们无从判断这是不是自己发的单。落库后即使调平台失败，
// 也留下一条可审计的 CREATED 记录（失败会把状态标成 FAILED）。
//
// 本函数只做编排，三步各自成函数：校验 → 落库 → 调平台并回填。
// 拆开的理由是「调平台」这一步有四种失败面（未配置/网络/平台报错/金额不符），
// 与建单本身无关，混在一个函数里会让主流程读不出主线。
func (a *App) CreatePayOrder(userID, amount int, subject string, notifyURL string) (*PayOrder, error) {
	return a.CreatePayOrderWithDevice(userID, amount, subject, notifyURL, "")
}

// CreatePayOrderWithDevice 建单并指定付款人设备（pc / mobile，空 = 不指定）
//
// 单独一个入口而不是给 CreatePayOrder 加参数：那个函数被旧调用点依赖，
// 加参数会迫使所有调用点跟着改（哪怕它们并不关心设备）。而「设备」
// 是 2026-12-05 平台新增的维度，只有用户端下单需要它。
func (a *App) CreatePayOrderWithDevice(userID, amount int, subject, notifyURL, appType string) (*PayOrder, error) {
	return a.CreatePayOrderFull(userID, amount, subject, notifyURL, appType, "")
}

// CreatePayOrderFull 建单的完整入口：可指定设备与支付方式（都为空 = 全部用默认）
//
// 参数已经到 6 个，仍用位置参数而不是结构体：调用点只有两个（用户端下单的
// 两条分支），引入一个只用一次的结构体反而多一层跳转。若将来参数继续增加，
// 再换成结构体。
func (a *App) CreatePayOrderFull(userID, amount int, subject, notifyURL, appType, payType string) (*PayOrder, error) {
	order, err := a.newPayOrderRow(userID, amount, subject, "")
	if err != nil {
		return nil, err
	}
	order.PayType = payType
	if err := a.requestPayOrder(order, notifyURL, appType); err != nil {
		return nil, err
	}
	return order, nil
}

// newPayOrderRow 校验入参并落一条 CREATED 记录
//
// productID 为空串表示「自定义金额充值」（不挂商品）；非空时它是商品 id 的
// 字符串形式，落进 pay_orders.product_id，供超时归还在关单时找回库存对象。
func (a *App) newPayOrderRow(userID, amount int, subject, productID string) (*PayOrder, error) {
	return a.newPayOrderRowSnap(userID, amount, subject, productID, nil)
}

// productSnapshot 下单时的商品发货条件快照（见 migrate_ordersnapshot.go）
//
// 只抄「决定发什么货」的字段，不抄价格：价格已经体现在 amount 列里，
// 再抄一份就成了两处真相，日后对账不知道该信哪个。
type productSnapshot struct {
	Kind       string
	TierMask   int
	TokenLimit int64
	// 分项额度：三项全 0 = 下单时商品就是历史商品（发货写单列）。必须进快照，
	// 否则「下单分项包 → 付款前被改成历史包」会发错口径。
	TokensHit, TokensMiss, TokensOut int64
	ExpireDays                       int
}

// newPayOrderRowSnap 落一条 CREATED 记录，可带商品发货快照
//
// snap 为 nil 表示「自定义金额充值」或历史调用点：此时不写快照列，
// 发货侧按 product_id 回查商品，与改造前完全一致。
func (a *App) newPayOrderRowSnap(userID, amount int, subject, productID string, snap *productSnapshot) (*PayOrder, error) {
	subject = strings.TrimSpace(subject)
	if userID <= 0 {
		return nil, payUserErr("未登录")
	}
	// 金额下限按「这笔单是什么」分流（2026-12-05 修正）
	//
	// 曾经这里无条件用 ValidatePayAmount（自助充值下限 1 元），后果是
	// 商品价虽然放开了 0.01 元，**购买商品时仍被充值下限拦下**——
	// 报「金额超出允许范围」，而那个错误看起来像是商品价格填错了。
	//
	// 两条链路的风险面本来就不同，共用校验是错的：
	//
	//	商品单：价格由管理员在后台设定，用户改不了 → 下限 0.01 元
	//	充值单：任何登录用户都能触发，金额由用户自己填 → 下限 1 元
	//
	// 判据用 productID 是否为空（与「落不落 pay_orders.product_id」同源），
	// 不另加一个 bool 参数——那会多一处可能与 productID 不一致的状态。
	if err := validateOrderAmount(amount, productID != ""); err != nil {
		return nil, err
	}
	if subject == "" {
		return nil, payUserErr("订单标题不能为空")
	}
	// 超长直接截断而不是报错：标题只用于展示，为它让用户重填一次不划算
	if len([]rune(subject)) > paySubjectMax {
		subject = string([]rune(subject)[:paySubjectMax])
	}

	outTradeNo, err := NewOutTradeNo()
	if err != nil {
		return nil, err
	}
	order := &PayOrder{
		OutTradeNo: outTradeNo, UserID: userID,
		Amount: amount, Subject: subject, Status: PayStatusCreated,
		ProductID: productID,
	}
	// 建单就写本地兜底过期时间（2026-12-05）
	//
	// 不能等平台回填：平台不返回 expire_at 时那笔单永不关闭，库存永久锁死
	// （订单 293 卡了 21 小时的成因）。这里先按 payExpireFallback 写一个确定
	// 的过期时刻，requestPayOrder 拿到平台更晚的时间会覆盖它。
	order.ExpireAt = a.Now().Add(payExpireFallback).Format("2006-01-02 15:04:05")
	// 库存状态与商品快照一起落库（2026-12-06）
	//
	// stock_state 建单时就写 RESERVED（调用方已扣过库存），而不是等关单时
	// 再补：否则「建单失败归还」与「超时关单归还」两条路径都会看到空状态，
	// 各还一次，把一份货还成两份（库存虚增 → 后续超卖）。
	// stock_state 是 NOT NULL 列（DDL 默认 ''），**绝不能写 NULL**（2026-12-06 修）
	//
	// 实测：自定义金额充值（productID 为空）时旧代码写 nil，MySQL 直接报
	//   1048 Column 'stock_state' cannot be null
	// 于是**所有充值单都建不出来**，用户点「充值」只会看到「创建订单失败」。
	// 这是加列时最容易踩的一脚：默认值 '' 看起来像可空，实际 NOT NULL。
	//
	// 语义上 '' 就表示「这笔单不涉及库存」（充值单没有库存对象），
	// 与「RELEASED（占用过又归还）」必须区分开——后者才参与归还判据。
	stockState := ""
	if productID != "" {
		stockState = StockStateReserved
	}
	// 快照整体传下去：分项额度加进来后已是 7 个字段，逐个拆成参数会让
	// 调用点变成 11 个位置参数。由 insertPayOrder 决定写哪些列（含降级）。
	//
	// 唯一键冲突只可能是随机串撞了（12 位十六进制 = 48 位随机），直接报错让人重试，
	// 不要「换个号重试」——那会把一次异常掩盖成偶发成功
	//
	if err := a.insertPayOrder(order, productID, stockState, snap); err != nil {
		return nil, payUserErr("创建订单失败，请稍后重试")
	}
	return order, nil
}

// PayOrderByNo 按我方订单号读订单（不存在返回 nil, nil）
func (a *App) PayOrderByNo(outTradeNo string) (*PayOrder, error) {
	if outTradeNo == "" || len(outTradeNo) > 64 {
		return nil, nil
	}
	// product_id 必须读出来：入账后的发货分支（productdeliver.go）靠它
	// 决定发什么货。漏读的表现是「买了高级月卡只充了余额」，且不报任何错。
	row, err := a.selectPayOrderByNo(outTradeNo)
	if err != nil || row == nil {
		return nil, nil
	}
	order := &PayOrder{
		ID:         int64(intOf(row, "id")),
		OutTradeNo: strOf(row, "out_trade_no"),
		OrderNo:    strOf(row, "order_no"),
		UserID:     intOf(row, "user_id"),
		Amount:     intOf(row, "amount"),
		// pay_amount 必须读出来：入账时的金额比对用它（实付含附加费）。
		// 漏读会退化成 0，而 0 在 paySettleDecision 里会被当成
		// 「平台实付 ≠ 0」→ 每笔单都被判金额不符而拒绝入账。
		PayAmount:   intOf(row, "pay_amount"),
		Subject:     strOf(row, "subject"),
		Status:      strOf(row, "status"),
		PayURL:      strOf(row, "pay_url"),
		ProductID:   strOf(row, "product_id"),
		ReviewState: strOf(row, "review_state"),
		StockState:  strOf(row, "stock_state"),
	}
	// 快照列可能为 NULL（历史订单）：用 NULL 判断而不是「值是否为 0」，
	// 因为 token_limit=0 是合法值（不限量），拿 0 当「没有快照」会把它
	// 误判成历史单，转而按当前商品配置发货。
	if kind, ok := row["product_kind"]; ok && kind != nil {
		order.HasSnapshot = true
		order.ProductKind = strOf(row, "product_kind")
		order.SnapTierMask = intOf(row, "snap_tier_mask")
		order.SnapTokenLimit = int64Of(row, "snap_token_limit")
		// 缺列（迁移未跑）或 NULL（加列前的老快照）都得到 0 → 按历史商品发货
		order.SnapTokensHit = int64Of(row, "snap_tokens_hit")
		order.SnapTokensMiss = int64Of(row, "snap_tokens_miss")
		order.SnapTokensOut = int64Of(row, "snap_tokens_out")
		order.SnapExpireDays = intOf(row, "snap_expire_days")
	}
	return order, nil
}
