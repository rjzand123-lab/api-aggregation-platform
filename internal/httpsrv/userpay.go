// 在线支付的用户端接口：pay_create（下单拿二维码）/ pay_status（轮询状态）。
//
// 为什么放在 httpsrv 而不是并进 userapi_part7.go（钱包）：
//
//	钱包那一支是「查余额/签到/兑换」的读与内部账务，而支付要跟外部平台
//	交互（超时、错误码、二维码内容），失败面完全不同。混在一个 switch 里
//	会让「钱包打不开」与「支付下单失败」共用同一段错误处理，排障时
//	分不清是哪一层的问题。
//
// 安全要点：
//   - pay_status 只能查**自己的**订单（order.UserID != uid 一律当不存在），
//     否则拿到别人单号就能看到别人充了多少
//   - 二维码内容（pay_url）只在 pay_create 的响应里出现，pay_status 不回它：
//     轮询是高频调用，没必要每次把二维码串带回去
//   - 金额一律用整数分，前端展示时再除 100，避免前后端两套浮点口径
package httpsrv

import (
	"net/http"
	"strings"

	"aiapigo/internal/app"
)

// userPayHandler 路由表适配器：把统一签名收窄成支付域需要的参数
//
// 路由表要求 (s, w, r, route, sess, user) 六参数，而支付两个接口都用不到
// session（uid 从 user 里取），这里丢掉 sess，避免在支付逻辑里出现
// 「看起来需要会话、其实没用」的误导。
func userPayHandler(s *Server, w http.ResponseWriter, r *http.Request, route string, _ *session, user map[string]any) {
	s.userPay(w, r, route, user)
}

// userPay 用户端支付接口入口（route = pay_create / pay_status）
func (s *Server) userPay(w http.ResponseWriter, r *http.Request, route string, user map[string]any) {
	uid := appInt(user, "id")

	switch route {
	case "pay_create":
		s.payCreate(w, r, uid)
	case "pay_status":
		s.payStatus(w, r, uid)
	default:
		apiErr(w, "未知接口", 404)
	}
}

// payCreate 创建订单并返回二维码内容
//
// 两种下单形态共用这一条路由（设计文档「四、用户端 / 下单」）：
//
//	传 product_id → 买商品：价格取自商品表、同时原子扣库存
//	不传        → 自定义金额充值：金额由用户填写（现有行为，不变）
//
// 为什么不让前端传「商品 id + 金额」两个字段：金额一旦由客户端提供，
// 就必须在服务端比对一次「它是否等于商品价」，而比对代码与「直接用商品价」
// 得到的结果完全一样——多一个字段只是多一个能被篡改的输入。
func (s *Server) payCreate(w http.ResponseWriter, r *http.Request, uid int) {
	if r.Method != http.MethodPost {
		apiErr(w, "仅支持 POST", 405)
		return
	}
	req, err := parsePayCreateBody(r)
	if err != nil {
		// 这里的 err 只可能来自 parsePayCreateBody 手写的校验文案
		// （"请求体必须是合法的 JSON" / "不支持的支付方式" / ValidatePayAmount），
		// 不含驱动或外部平台原文，可以原样展示；换成包装错误时必须改 serverErr。
		apiErr(w, err.Error(), 400)
		return
	}
	// 下单会同步打外部平台（最长 10s），按 IP 限速防被当成「免费探测平台」的入口
	ip := clientIP(r)
	if s.throttleLocked("pay_create", ip) {
		apiErr(w, "下单过于频繁，请稍后再试", 429)
		return
	}
	order, err := s.createPayOrderByReq(uid, req)
	if err != nil {
		s.throttleFail("pay_create", ip)
		// 只回我们自己写的业务文案；平台/网络错误一律折叠成一句通用提示，
		// 避免把外部 URL、平台原始 message 这类内部细节漏给前端
		if msg, ok := payUserMessage(err); ok {
			apiErr(w, msg, 400)
			return
		}
		apiErr(w, "下单失败，请稍后重试", 500)
		return
	}
	apiOK(w, payCreateResponse(order))
}

// payCreateResponse 下单成功的响应体
//
// 单独一个函数只是为了让 payCreate 主流程读得完（原函数 53 行，超目标线），
// 字段口径都写在下面这段注释里：
//
//	order_no   平台单号，前端用它拼支付页地址。此前没回这个字段，前端只能
//	           拿 pay_url 当链接跳转——而文档 4.1 写明 pay_url 不保证是可
//	           跳转网址（当面付是内容串、微信是 weixin:// 协议）
//	amount     订单金额（入账金额）
//	pay_amount 实付（含平台附加费）：前端展示「应付」用它，用户才不会看到
//	           6 元、到收银台却要付 6.3 元
//	pay_url    平台返回的支付内容串（不保证可跳转），兜底展示
//	pay_page   平台支付页：推荐的付款入口，自动适配手机/电脑，二维码由
//	           平台渲染，本站不生成也不需要生成二维码图片
//	can_pay    平台算好的「现在还能不能付」。false 时前端不该展示收银台
//	           （文档 4.1：幂等重试可能拿回一张已过期的单，pay_url 为空串）。
//	           平台没返回该字段时不下发，前端按「能付」兜底。
func payCreateResponse(order *app.PayOrder) map[string]any {
	resp := map[string]any{
		"out_trade_no": order.OutTradeNo,
		"order_no":     order.OrderNo,
		"amount":       order.Amount,
		"pay_amount":   order.PayAmount,
		"subject":      order.Subject,
		"status":       order.Status,
		"pay_url":      order.PayURL,
		"pay_page":     app.PayPageURL(order.OrderNo),
		"expire_at":    order.ExpireAt,
	}
	if order.CanPay != nil {
		resp["can_pay"] = *order.CanPay
	}
	// JSAPI 调起参数（微信内浏览器）：原样下发，前端交给 WeixinJSBridge。
	// 这类订单的 pay_url 恒为空串，前端必须按 jsapi 存在与否切换渲染方式，
	// 不能一律当二维码展示（那会渲染出一个空码）。
	if order.JSAPI != nil {
		resp["jsapi"] = order.JSAPI
	}
	return resp
}

// payStatus 查询订单状态（前端轮询用）
//
// 轮询是主动查单：本地还是 CREATED 时它会去问平台，因此「没有公网回调」
// 的部署也能确认到账（文档要求保留查单兜底）。
func (s *Server) payStatus(w http.ResponseWriter, r *http.Request, uid int) {
	// 单号既接受 query 也接受 JSON 体：轮询方（前端 fetch）习惯放 body，
	// 而 curl/日志回放习惯放 query，两种都认能省掉一整类「参数没带对」的工单
	outTradeNo := strings.TrimSpace(r.URL.Query().Get("out_trade_no"))
	if outTradeNo == "" {
		if body, err := decodeJSONBody(r); err == nil {
			outTradeNo = strings.TrimSpace(strOf(body, "out_trade_no"))
		}
	}
	// 单号形状校验：我方单号是 28 位「YQ+时间+随机」，超长/为空一律直接拒，
	// 不让任意字符串进到 SQL 与平台请求里
	if outTradeNo == "" || len(outTradeNo) > 64 {
		apiErr(w, "订单号无效", 400)
		return
	}
	// 归属校验：先按单号取，再比对 user_id。不把 user_id 塞进 SQL 条件，
	// 是为了让「不是你的单」与「单不存在」返回完全一样的错误，避免被用来
	// 探测别人单号是否存在
	order, err := s.App.PayOrderByNo(outTradeNo)
	if err != nil || order == nil || order.UserID != uid {
		apiErr(w, "订单不存在", 400)
		return
	}
	// 未到终态才去问平台；已 PAID/REFUNDED 直接回本地状态（省一次外部请求）
	if order.Status != app.PayStatusPaid && order.Status != app.PayStatusRefunded {
		if synced, err := s.App.SyncPayOrder(outTradeNo); err == nil && synced != nil {
			order = synced
		}
	}
	apiOK(w, map[string]any{
		"out_trade_no": order.OutTradeNo,
		"order_no":     order.OrderNo,
		"amount":       order.Amount,
		"status":       order.Status,
		"paid":         order.Status == app.PayStatusPaid,
	})
}
