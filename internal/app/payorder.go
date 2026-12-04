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
	"errors"
	"log"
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
	order, err := a.newPayOrderRow(userID, amount, subject, "")
	if err != nil {
		return nil, err
	}
	if err := a.requestPayOrder(order, notifyURL); err != nil {
		return nil, err
	}
	return order, nil
}

// newPayOrderRow 校验入参并落一条 CREATED 记录
//
// productID 为空串表示「自定义金额充值」（不挂商品）；非空时它是商品 id 的
// 字符串形式，落进 pay_orders.product_id，供超时归还在关单时找回库存对象。
func (a *App) newPayOrderRow(userID, amount int, subject, productID string) (*PayOrder, error) {
	subject = strings.TrimSpace(subject)
	if userID <= 0 {
		return nil, payUserErr("未登录")
	}
	if err := ValidatePayAmount(amount); err != nil {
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
	// 唯一键冲突只可能是随机串撞了（12 位十六进制 = 48 位随机），直接报错让人重试，
	// 不要「换个号重试」——那会把一次异常掩盖成偶发成功
	if _, _, err := a.DB.Exec(
		"INSERT INTO pay_orders (out_trade_no, user_id, amount, subject, product_id, status) VALUES (?,?,?,?,?,?)",
		order.OutTradeNo, order.UserID, order.Amount, order.Subject,
		nilIfEmpty(productID), order.Status); err != nil {
		return nil, payUserErr("创建订单失败，请稍后重试")
	}
	return order, nil
}

// requestPayOrder 调平台下单并把结果回填到订单
//
// 任何一步失败都把订单标成 FAILED（带状态条件，不会误伤已 PAID 的单），
// 这样「用户说下单失败了」时能查到痕迹，而不是查无此单。
func (a *App) requestPayOrder(order *PayOrder, notifyURL string) error {
	client, err := a.NewPayClient()
	if err != nil {
		a.markPayOrderFailed(order.OutTradeNo)
		return err
	}
	data, err := client.CreateOrder(PayCreateReq{
		OutTradeNo: order.OutTradeNo, Amount: order.Amount,
		Subject: order.Subject, UserID: order.UserID, NotifyURL: notifyURL,
	})
	if err != nil {
		a.markPayOrderFailed(order.OutTradeNo)
		return err
	}
	// 平台返回的 amount 是**实付**（订单金额 + 附加费），不是订单金额。
	// 这里只做「不能少收」的方向性校验：实付小于订单金额说明平台把我们的
	// 金额改小了，那笔钱不该认；大于等于都是正常的附加费。
	//
	// 不能要求严格相等：文档七写明实付 = 商品金额 + 附加费，附加费由通道
	// 配置决定。2026-12-03 之前的实现比的是严格相等，平台一旦给通道配了
	// 附加费就会「所有下单都失败」，而平台侧订单已建、用户仍可能付钱。
	// 平台未返回 amount（字段缺失）时按订单金额处理，与 platformPayAmount
	// 的兜底口径一致——否则 0 < 订单金额会把这笔单误判成「平台改小了金额」。
	if payFen := platformPayAmount(data, order.Amount); payFen < order.Amount {
		a.markPayOrderFailed(order.OutTradeNo)
		log.Printf("pay: 下单金额小于订单金额 out_trade_no=%s 订单=%d 平台实付=%d，已拒绝",
			order.OutTradeNo, order.Amount, payFen)
		return errPayAmountMismatch
	}
	order.OrderNo = data.OrderNo
	order.Status = data.Status
	order.PayURL = data.PayURL
	order.ExpireAt = data.ExpireAt
	order.PayAmount = platformPayAmount(data, order.Amount)
	if _, _, err := a.DB.Exec(
		"UPDATE pay_orders SET order_no=?, status=?, pay_url=?, expire_at=?, pay_amount=? WHERE out_trade_no=?",
		order.OrderNo, order.Status, order.PayURL, payExpireValue(data.ExpireAt, a.loc),
		order.PayAmount, order.OutTradeNo); err != nil {
		// 必须把原始错误记下来：2026-12-04 pay_url varchar(500) 装不下
		// 支付宝收银台 URL（实测 1100+ 字符），这里却只回一句「保存订单失败」，
		// 日志里没有任何 DB 错误，排查时完全看不到是 Data too long。
		// 订单保持 CREATED（不标 FAILED）：平台单已建，定时查单仍可兜底入账。
		log.Printf("pay: 保存平台下单结果失败 out_trade_no=%s order_no=%s url_chars=%d pay_amount=%d: %v",
			order.OutTradeNo, order.OrderNo, len([]rune(order.PayURL)), order.PayAmount, err)
		return errors.New("保存订单失败")
	}
	return nil
}

// markPayOrderFailed 平台交互失败时把订单标成 FAILED
//
// 只在 CREATED 上生效（带状态条件），避免把一笔已经 PAID 的单误标失败。
// 失败本身只打日志不返回错误：它不影响主流程的错误响应。
func (a *App) markPayOrderFailed(outTradeNo string) {
	if _, _, err := a.DB.Exec(
		"UPDATE pay_orders SET status=? WHERE out_trade_no=? AND status=?",
		PayStatusFailed, outTradeNo, PayStatusCreated); err != nil {
		log.Printf("pay: 标记订单失败状态出错 out_trade_no=%s: %v", outTradeNo, err)
	}
}

// PayOrderByNo 按我方订单号读订单（不存在返回 nil, nil）
func (a *App) PayOrderByNo(outTradeNo string) (*PayOrder, error) {
	if outTradeNo == "" || len(outTradeNo) > 64 {
		return nil, nil
	}
	// product_id 必须读出来：入账后的发货分支（productdeliver.go）靠它
	// 决定发什么货。漏读的表现是「买了高级月卡只充了余额」，且不报任何错。
	row, err := a.DB.QueryRow(
		"SELECT id, out_trade_no, order_no, user_id, amount, pay_amount, subject, status, pay_url, product_id "+
			"FROM pay_orders WHERE out_trade_no = ? LIMIT 1",
		outTradeNo)
	if err != nil || row == nil {
		return nil, nil
	}
	return &PayOrder{
		ID:         int64(intOf(row, "id")),
		OutTradeNo: strOf(row, "out_trade_no"),
		OrderNo:    strOf(row, "order_no"),
		UserID:     intOf(row, "user_id"),
		Amount:     intOf(row, "amount"),
		// pay_amount 必须读出来：入账时的金额比对用它（实付含附加费）。
		// 漏读会退化成 0，而 0 在 paySettleDecision 里会被当成
		// 「平台实付 ≠ 0」→ 每笔单都被判金额不符而拒绝入账。
		PayAmount:  intOf(row, "pay_amount"),
		Subject:    strOf(row, "subject"),
		Status:     strOf(row, "status"),
		PayURL:     strOf(row, "pay_url"),
		ProductID:  strOf(row, "product_id"),
	}, nil
}
