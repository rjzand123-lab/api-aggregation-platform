// 调平台下单并把结果回填到订单（2026-12-05 从 payorder.go 拆出）。
//
// ## 为什么单独一个文件
//
// payorder.go 在加入「建单即写本地兜底过期时间」后到 212 行，超过 200 行
// 目标线。但拆分的真正理由是职责：payorder.go 管的是「我方订单怎么落库、
// 怎么读回」，本文件管的是「怎么跟外部平台打交道」。
//
// 两者的失败面完全不同：
//
//	落库侧  —— 唯一键冲突、SQL 错误、列装不下（pay_url 事故）
//	平台侧  —— 未配置、网络超时、平台报错、实付金额被改小
//
// 混在一个文件里时，「回填失败该不该回滚库存」这种跨两侧的判断很容易
// 被写漏（2026-12-04 的 pay_url 事故就是回填失败只回一句「保存订单失败」，
// 日志里看不到真实原因）。
package app

import (
	"errors"
	"log"
)

// requestPayOrder 调平台下单并把结果回填到订单
//
// 任何一步失败都把订单标成 FAILED（带状态条件，不会误伤已 PAID 的单），
// 这样「用户说下单失败了」时能查到痕迹，而不是查无此单。
func (a *App) requestPayOrder(order *PayOrder, notifyURL, appType string) error {
	client, err := a.NewPayClient()
	if err != nil {
		a.markPayOrderFailed(order.OutTradeNo)
		return err
	}
	// 支付方式：订单上带了（用户自己选的）就用它，否则用配置的默认值。
	// 在客户端构造后覆盖而不是给 NewPayClient 加参数：那个函数被查单、
	// 回调等多处调用，它们都只关心「配置的默认方式」，不该被迫传一个空值。
	if order.PayType != "" {
		client.PayType = a.PayTypeOrDefault(order.PayType)
	}
	data, err := client.CreateOrder(PayCreateReq{
		OutTradeNo: order.OutTradeNo, Amount: order.Amount,
		Subject: order.Subject, UserID: order.UserID, NotifyURL: notifyURL,
		AppType: appType,
	})
	if err != nil {
		// 平台调用失败要分成两类，不能一律标 FAILED 并归还库存（2026-12-06）
		//
		//	确定失败：未配置 / 平台明确回错误码 → 平台侧没建单，可以放心标
		//	          FAILED 并归还库存
		//	不确定：网络超时、响应不是 JSON、连接中断 → **平台可能已经建单**，
		//	          用户手里的二维码也许还能付。此时若标 FAILED 并归还库存，
		//	          就会出现「用户付了钱、库存已还、本地已放弃」的三重错位，
		//	          只能靠人工兜底。
		//
		// 因此不确定的失败保持 CREATED、保留库存，交给定时查单（paysweep）
		// 与超时关单（productexpire）继续收敛；用户重试下单会拿到新单，
		// 旧单若最终没付会在过期时把库存还回来。
		if payCreateFailureCertain(err) {
			a.markPayOrderFailed(order.OutTradeNo)
			return &payCreateDefiniteError{err: err}
		}
		log.Printf("pay: 下单结果不确定（保留 CREATED 待查单）out_trade_no=%s: %v",
			order.OutTradeNo, err)
		return &payCreateUncertainError{err: err}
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
	a.applyPayCreateResult(order, data)
	return a.savePayCreateResult(order)
}

// applyPayCreateResult 把平台返回的字段写进订单对象（不碰数据库）
//
// 与落库分开是为了让「字段映射」和「SQL 写错」两类问题在代码上就隔开：
// 前者是平台契约变更，后者是持久化失败，排查方向完全不同。
func (a *App) applyPayCreateResult(order *PayOrder, data *PayOrderData) {
	order.OrderNo = data.OrderNo
	order.Status = data.Status
	order.PayURL = data.PayURL
	// 过期时间：平台给了合法值才覆盖本地兜底（2026-12-05）
	//
	// 旧实现无条件写 payExpireValue(...)，而它解析失败返回 nil ——
	// 平台换个时间格式就会把建单时写好的兜底值抹成 NULL，
	// 订单从此永不关闭、库存永久锁死。这里只在拿到有效时间时才覆盖。
	if exp := payExpireValue(data.ExpireAt, a.loc); exp != nil {
		order.ExpireAt = exp.(string)
	}
	order.PayAmount = platformPayAmount(data, order.Amount)
	// can_pay 原样带上去（文档：判断能不能付只认它，不认 status 也不认
	// expire_at 与本地时间的比较）。不落库：它是一份实时快照，存下来第二天
	// 就是错的。
	order.CanPay = data.CanPay
	// JSAPI 调起参数（微信内浏览器）：有就带上去，前端据此调起微信支付。
	// 这类订单的 pay_url 恒为空串，前端不能再当二维码渲染。
	order.JSAPI = data.JSAPI
}

// savePayCreateResult 把平台下单结果落库
//
// 失败时**不标 FAILED**：平台单已经建了，用户仍可能付款，
// 保持 CREATED 才能让定时查单（paysweep.go）继续兜底入账。
func (a *App) savePayCreateResult(order *PayOrder) error {
	// 状态只允许从 CREATED 回填（2026-12-06）
	//
	// 旧 SQL 无条件写 status：平台下单是慢操作（最长 10s），而在这段窗口里
	// 用户完全可能已经扫码付完款、回调把订单改成了 PAID 并发了货。此时
	// 这条回填把 PAID 覆写回平台返回的 CREATED，订单就成了「钱收了、
	// 状态是未付」——查单短路、发货标记丢失，超时任务还会再关一次单并
	// 归还库存。
	//
	// 因此状态回填带 CREATED 条件；其余字段（单号/二维码/实付/过期时间）
	// 无论状态如何都该写，它们不影响钱货判定。
	if _, _, err := a.DB.Exec(
		"UPDATE pay_orders SET order_no=?, pay_url=?, expire_at=?, pay_amount=?, "+
			"status = CASE WHEN status = ? THEN ? ELSE status END WHERE out_trade_no=?",
		order.OrderNo, order.PayURL, order.ExpireAt, order.PayAmount,
		PayStatusCreated, order.Status, order.OutTradeNo); err != nil {
		// 必须把原始错误记下来：2026-12-04 pay_url varchar(500) 装不下
		// 支付宝收银台 URL（实测 1100+ 字符），这里却只回一句「保存订单失败」，
		// 日志里没有任何 DB 错误，排查时完全看不到是 Data too long。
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
