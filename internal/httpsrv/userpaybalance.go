// 用户端「用充值余额直接买额度包」（route = pay_balance，2026-12-08）。
// 不复用 pay_create：那个语义是去收银台等支付，余额支付建单即已支付；
// 共用一个路由会让前端靠「有没有 pay_url」猜结果，猜错就是重复下单。
// 入参形态与 pay_create 一致，解析与金额校验复用同一套函数，不另写公式。
package httpsrv

import (
	"errors"
	"net/http"
	"strings"

	"aiapigo/internal/app"
)

// userPayBalanceHandler 路由表适配器：把统一签名收窄成「只关心 uid」
//
// 与 userPayHandler 同样的理由：本接口不用 session，收窄后 handler 里
// 不会出现「看起来需要会话、其实没用」的误导。
func userPayBalanceHandler(s *Server, w http.ResponseWriter, r *http.Request, _ string, _ *session, user map[string]any) {
	s.payBalance(w, r, appInt(user, "id"))
}

// payBalance 用充值余额买额度包。请求体三种形态：买预设商品 {product_id, idem}、
// 自定义包按金额 {custom_tier, amount, idem}、按额度 {custom_tier, tokens, idem}。
// idem 是前端生成的幂等键（双击/重试/浏览器重发都必须同一个值），缺失一律拒绝——
// 「忘传就退化成不幂等」是资金路径上最不能接受的设计。
func (s *Server) payBalance(w http.ResponseWriter, r *http.Request, uid int) {
	if r.Method != http.MethodPost {
		apiErr(w, "仅支持 POST", 405)
		return
	}
	body, err := decodeJSONBody(r)
	if err != nil {
		apiErr(w, "请求体必须是合法的 JSON", 400)
		return
	}
	idem := strings.TrimSpace(strOf(body, "idem"))
	if idem == "" {
		apiErr(w, "缺少请求标识，请刷新页面后重试", 400)
		return
	}
	// 与 pay_create 同一条限速：余额支付虽然不打外部平台，但它会写钱，
	// 被脚本反复触发同样危险（每次失败都可能锁住一行余额）。
	ip := clientIP(r)
	if s.throttleLocked("pay_balance", ip) {
		apiErr(w, "操作过于频繁，请稍后再试", 429)
		return
	}
	res, err := s.doPayBalance(uid, body, idem)
	if err != nil {
		s.throttleFail("pay_balance", ip)
		if msg, ok := payUserMessage(err); ok {
			apiErr(w, msg, 400)
			return
		}
		apiErr(w, "余额支付失败，请稍后重试", 500)
		return
	}
	apiOK(w, payBalanceResponse(res))
}

// doPayBalance 按请求形态分发到「买商品」或「买自定义额度包」
func (s *Server) doPayBalance(uid int, body map[string]any, idem string) (*app.BalancePurchaseResult, error) {
	if pid := appInt(body, "product_id"); pid > 0 {
		return s.App.BuyProductWithBalance(uid, pid, idem)
	}
	ct := appInt(body, "custom_tier")
	if ct <= 0 {
		return nil, errors.New("请指定要购买的商品")
	}
	if !app.CustomTierValid(ct) {
		return nil, app.ErrCustomTier
	}
	tokens := int64(appInt(body, "tokens"))
	amount := appInt(body, "amount")
	if tokens <= 0 && amount <= 0 {
		return nil, errors.New("请填写金额或额度")
	}
	return s.App.BuyCustomQuotaWithBalance(uid, amount, tokens, ct,
		strings.TrimSpace(strOf(body, "custom_version")), idem)
}

// payBalanceResponse 余额支付成功的响应体
//
// 刻意**不带** pay_url / pay_page：这一单没有收银台。带上它们会让前端
// 误以为自己还要展示二维码，而那一屏已经没有任何东西可付了。
func payBalanceResponse(res *app.BalancePurchaseResult) map[string]any {
	out := map[string]any{
		"out_trade_no":  res.Order.OutTradeNo,
		"subject":       res.Order.Subject,
		"amount":        res.AmountFen,
		"status":        res.Order.Status,
		"paid":          true,
		"pay_method":    app.PayMethodBalance,
		"topup_balance": res.TopupAfter,
		"duplicated":    res.Duplicated,
	}
	return out
}
