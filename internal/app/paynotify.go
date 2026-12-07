// 支付回调与查单入账——本项目「唯一会让钱变多」的代码路径。
// 豁免：210 行（200 目标线之上，240 死线之下）。原因：ParsePayNotify / signParams / HandlePayNotify / SyncPayOrder / confirmAndSettle / settlePaidOrder 是同一条「验签→查单→校金额→幂等入账」资金路径的分步实现，四道闸门必须能在同一屏内逐条对照。
// 已确认：无重复代码（check-duplicates.sh 已跑，本文件无真重复函数）、职责单一、无法按子流程继续拆。
//
// 读这个文件只需要记住四件事（每一条都对应一个真实可被利用的漏洞）：
//
//  1. **回调体只是通知，不是事实**。收到回调后必须由服务端主动调
//     /api/v1/pay/query 拿平台结论；只有平台返回 PAID 且金额与订单完全
//     相等才入账。若直接信回调体，任何人构造一个 POST 就能给自己加钱
//     ——回调地址是公网可达的。
//  2. **验签必须在查单之前**。先验签能挡掉绝大多数伪造流量，省掉对平台的
//     无效请求；验签用 SignEqual（常量时间比较），不能用 ==。
//  3. **幂等靠数据库，不靠内存标记**。入账前执行带状态条件的 UPDATE，
//     影响行数 == 1 才真正加钱。多实例部署时内存标记必然失效，唯一索引
//     与行锁不会。
//  4. **金额口径两套**。回调体 amount 是「元」字符串，查单 amount 是「分」
//     整数，两者都要换算成我方订单的分再比较（PayYuanToFen）。
//
// 失败一律返回错误给上层，由上层回简洁的失败响应——具体原因只进日志，
// 不回给回调方（回调方是外部系统，多给一个字都是信息泄露）。
package app

import (
	"encoding/json"
	"errors"
	"log"
	"strconv"
)

// PayNotify 平台回调报文
//
// 字段严格对应文档「六、回调通知」。注意 amount 是**元**的两位小数字符串，
// 与查单接口返回的整数分不同——这个差异是本文件最容易写错的地方。
type PayNotify struct {
	Code       int    `json:"code"`
	Msg        string `json:"msg"`
	TradeNo    string `json:"trade_no"`
	OutTradeNo string `json:"out_trade_no"`
	Type       string `json:"type"`
	Amount     string `json:"amount"`
	Sign       string `json:"sign"`
	Timestamp  int64  `json:"timestamp"`
}

// ParsePayNotify 解析回调报文
func ParsePayNotify(body []byte) (*PayNotify, error) {
	var n PayNotify
	if err := json.Unmarshal(body, &n); err != nil {
		return nil, errors.New("回调报文不是合法 JSON")
	}
	if n.OutTradeNo == "" {
		return nil, errors.New("回调缺少 out_trade_no")
	}
	return &n, nil
}

// signParams 回调体转成签名参数表
//
// 文档要求「取除 sign 外的全部非空字段（含 code/msg/amount/timestamp）」。
// 注意 code 是数字 0/1，不能因为「0 看起来像空值」而跳过：平台把 1 拼进去，
// 我们跳过就必然验签失败。因此这里只按**字符串是否为空**过滤，
// 数字字段一律先转字符串。
func (n *PayNotify) signParams() map[string]string {
	p := map[string]string{
		"code":         strconv.Itoa(n.Code),
		"msg":          n.Msg,
		"trade_no":     n.TradeNo,
		"out_trade_no": n.OutTradeNo,
		"type":         n.Type,
		"amount":       n.Amount,
	}
	if n.Timestamp > 0 {
		p["timestamp"] = strconv.FormatInt(n.Timestamp, 10)
	}
	return p
}

// HandlePayNotify 处理平台回调：验签 → 查单 → 校金额 → 幂等入账
//
// 返回 nil 表示「已确认到账或早已确认过」，上层据此回 success 让平台停止重试。
// 返回错误表示本次不认，上层回非 success，平台会按 1/5/15/30 分… 重试。
func (a *App) HandlePayNotify(body []byte) error {
	n, err := ParsePayNotify(body)
	if err != nil {
		return err
	}
	client, err := a.NewPayClient()
	if err != nil {
		return err
	}
	if !SignEqual(n.signParams(), client.APIKey, n.Sign) {
		// 只记单号不记报文：报文里含签名与金额，日志会被运维带走
		log.Printf("pay: 回调验签失败 out_trade_no=%s", n.OutTradeNo)
		return errors.New("验签失败")
	}

	order, err := a.PayOrderByNo(n.OutTradeNo)
	if err != nil || order == nil {
		log.Printf("pay: 回调订单不存在 out_trade_no=%s", n.OutTradeNo)
		return errors.New("订单不存在")
	}
	// 回调体里的金额换算成「分」，与**实付**金额严格比对。
	// 这一步不能省：平台侧金额若被篡改（或报文被换单号重放），
	// 唯一能发现的地方就是这里。
	//
	// 比的是 PayAmount（实付 = 订单金额 + 附加费）而不是 Amount：
	// 平台按通道配附加费，回调回报的也是实付，拿订单金额去比必然不等。
	// 期望值走 expectedPayFen（旧单缺 pay_amount 列时退回订单金额）。
	notifyFen, err := PayYuanToFen(n.Amount)
	if err != nil || notifyFen != expectedPayFen(order) {
		log.Printf("pay: 回调金额与订单不一致 out_trade_no=%s 应付(含附加费)=%d 回调=%q，已拒绝",
			order.OutTradeNo, expectedPayFen(order), n.Amount)
		return errors.New("金额不一致")
	}
	return a.confirmAndSettle(client, order)
}

// SyncPayOrder 主动查单同步（前端轮询 / 无回调兜底）
//
// 与回调走同一条入账路径：都是「先问平台，再由 settlePaidOrder 决定加不加钱」。
// 之所以不能省掉查单直接看本地状态：本地状态是上一次确认的结果，
// 用户刚付完的那一刻本地还是 CREATED。
func (a *App) SyncPayOrder(outTradeNo string) (*PayOrder, error) {
	order, err := a.PayOrderByNo(outTradeNo)
	if err != nil || order == nil {
		return nil, errors.New("订单不存在")
	}
	// 已终态的单子不必再打平台（PAID 已是最终态；REFUNDED 要人工处理）
	if order.Status == PayStatusPaid || order.Status == PayStatusRefunded {
		return order, nil
	}
	client, err := a.NewPayClient()
	if err != nil {
		return order, err
	}
	if err := a.confirmAndSettle(client, order); err != nil {
		return order, err
	}
	return a.PayOrderByNo(outTradeNo)
}

// confirmAndSettle 向平台确认这笔单的真实状态，PAID 且金额相符才入账
//
// 回调与轮询共用：两条入口必须走同一套判据，否则「回调严格、轮询宽松」
// 就等于留了一个后门。
func (a *App) confirmAndSettle(client *PayClient, order *PayOrder) error {
	data, err := client.QueryOrder(order.OutTradeNo)
	if err != nil {
		return err
	}
	// 判据只有一个出口：paystate.go 的纯函数（可穷举单测）。
	// 只有「本地 CREATED + 平台 PAID + 实付金额相等」才入账。
	//
	// 期望值取 order.PayAmount（下单时回填的实付），旧单没有该列时为 0，
	// 由 expectedPayFen 退回订单金额——与改造前的口径一致。
	return a.applyPayDecision(
		paySettleDecision(order.Status, expectedPayFen(order), data.Status, platformPayAmount(data, order.Amount)),
		order, data.OrderNo)
}

// settlePaidOrder 幂等入账
//
// 关键在 WHERE 里的 status='CREATED'：
//
//	第一次：CREATED → PAID，影响 1 行 → 入账
//	重复回调：已是 PAID，影响 0 行 → 直接返回，不入账
//	并发两个回调：行锁保证只有一个能拿到 1 行
//
// 这是本项目唯一允许「凭外部事件加钱」的地方，因此判据必须是数据库
// 的行级条件，而不是应用层的 if status != PAID（并发下两个请求会同时通过）。
func (a *App) settlePaidOrder(order *PayOrder, platformOrderNo string) error {
	affected, _, err := a.DB.Exec(
		"UPDATE pay_orders SET status=?, paid_at=NOW(), order_no=? WHERE out_trade_no=? AND status=?",
		PayStatusPaid, platformOrderNo, order.OutTradeNo, PayStatusCreated)
	if err != nil {
		log.Printf("pay: 更新订单状态失败 out_trade_no=%s: %v", order.OutTradeNo, err)
		return errors.New("更新订单失败")
	}
	if affected != 1 {
		// 影响 0 行 = 这笔已经入过账（或状态已不是 CREATED）。
		// 对平台而言这是成功，回 success 让它别再重试。
		//
		// 但「已入过账」不等于「已发过货」：上一次可能在入账与发货之间
		// 崩了（见 paydeliver_recover.go 文件头）。所以这里补一次单订单
		// 恢复——重复回调因此成为一条**安全的**补救入口。
		//
		// 安全性来自 recoverOneDeliver 自己：它复核 deliver_state、租约、
		// 发货记录三重条件，不符合就什么都不做。绝不在这里重跑
		// deliverPaidOrder——那等于绕过所有闸门。
		a.recoverOneDeliver(order.OutTradeNo)
		return nil
	}
	// 发货按商品类型走（productdeliver.go）：充值只加余额，档位包/额度包
	// 发一份付费额度包，档位包额外提等级。
	//
	// **必须在上面的条件 UPDATE 影响 1 行之后**：那条 UPDATE 是唯一的幂等闸，
	// 把发货放在它之前（或另开一条入账路径）等于给重复发货开后门。
	//
	// deliverPaidOrderGuarded 刻意不返回错误：钱已到账，此时报错会让平台重试
	// 回调，而重试会因为订单已是 PAID 被跳过 —— 反而永远发不出去。失败由它
	// 自己记醒目日志并把订单标成需人工补发。
	//
	// 用带闸门的版本而不是 deliverPaidOrder：闸门会给这一单登记唯一发货记录
	// 并占租约，万一本次执行途中崩溃，下一轮恢复才分得清「没开始」与
	// 「可能发了一半」（见 paydeliver_guard.go）。
	a.deliverPaidOrderGuarded(order)
	log.Printf("pay: 入账成功 user_id=%d out_trade_no=%s amount_fen=%d product_id=%s",
		order.UserID, order.OutTradeNo, order.Amount, order.ProductID)
	return nil
}
