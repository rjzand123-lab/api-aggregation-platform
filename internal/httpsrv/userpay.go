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
	"errors"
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
// 请求体：{"amount": 600, "subject": "余额充值"}
// amount 单位是**分**（与平台口径一致），前端负责「元 → 分」的换算。
func (s *Server) payCreate(w http.ResponseWriter, r *http.Request, uid int) {
	if r.Method != http.MethodPost {
		apiErr(w, "仅支持 POST", 405)
		return
	}
	amount, subject, err := parsePayCreateBody(r)
	if err != nil {
		apiErr(w, err.Error(), 400)
		return
	}
	// 下单会同步打外部平台（最长 10s），按 IP 限速防被当成「免费探测平台」的入口
	ip := clientIP(r)
	if s.throttleLocked("pay_create", ip) {
		apiErr(w, "下单过于频繁，请稍后再试", 429)
		return
	}
	order, err := s.App.CreatePayOrder(uid, amount, subject, s.payNotifyURL())
	if err != nil {
		s.throttleFail("pay_create", ip)
		// 只回我们自己写的业务文案；平台/网络错误一律折叠成一句通用提示，
		// 避免把外部 URL、平台原始 message 这类内部细节漏给前端
		var ue *app.PayUserError
		if errors.As(err, &ue) {
			apiErr(w, ue.Msg, 400)
			return
		}
		apiErr(w, "下单失败，请稍后重试", 500)
		return
	}
	apiOK(w, map[string]any{
		"out_trade_no": order.OutTradeNo,
		"amount":       order.Amount,
		"subject":      order.Subject,
		"status":       order.Status,
		// 二维码**内容**（不是图片）：前端用本地 QR 库渲染，避免把
		// 二维码图片地址暴露给第三方，也不用后端生成图片
		"pay_url":   order.PayURL,
		"expire_at": order.ExpireAt,
	})
}

// parsePayCreateBody 解析并校验下单入参
//
// 校验放在这里（而不是只靠建单函数）是有意的双重保险：建单函数是业务权威，
// 但处理器需要把「参数错」与「外部失败」分开处理——参数错不计进限速，
// 否则用户手滑输错一次金额就被锁 15 分钟。
func parsePayCreateBody(r *http.Request) (int, string, error) {
	body, err := decodeJSONBody(r)
	if err != nil {
		return 0, "", errors.New("请求体必须是合法的 JSON")
	}
	amount := appInt(body, "amount")
	subject := strings.TrimSpace(strOf(body, "subject"))
	if subject == "" {
		subject = "余额充值"
	}
	// ValidatePayAmount 的文案是我们自己写的固定句子，可以原样展示给用户
	if err := app.ValidatePayAmount(amount); err != nil {
		return 0, "", err
	}
	return amount, subject, nil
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
		"amount":       order.Amount,
		"status":       order.Status,
		"paid":         order.Status == app.PayStatusPaid,
	})
}
