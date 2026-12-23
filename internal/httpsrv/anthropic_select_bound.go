// /v1/messages 的绑定优先选源：auto 与带档位前缀不参与绑定。
package httpsrv

import (
	"net/http"
	"strings"

	"aiapigo/internal/app"
)

// anthropicBindEligible 是否允许走绑定优先：auto、带档位前缀、无指纹都不参与。
func anthropicBindEligible(bare string, tier *int, fingerprint string) bool {
	if bare == "" || strings.EqualFold(bare, "auto") {
		return false
	}
	if tier != nil {
		return false
	}
	return fingerprint != ""
}

// anthropicSelectSourceWithBound /v1/messages 选源：先试绑定，再普通调度
//
// 开关 messages_bound_priority 关闭时，行为与改造前**逐字节一致**
// （直接转调 anthropicSelectSource，不做任何额外 Redis 读）。
func (s *Server) anthropicSelectSourceWithBound(w http.ResponseWriter, r *http.Request,
	chatBody map[string]any, bare string, tier *int, c *app.Client, sess app.SessionIdentity) (map[string]any, string, bool) {

	if !s.App.MessagesBoundPriorityOn() {
		return s.anthropicSelectSource(w, chatBody, bare, c)
	}
	if anthropicBindEligible(bare, tier, sess.Fingerprint) {
		if src, model, handled := s.tryAnthropicBound(w, bare, c, sess); handled || src != nil {
			return src, model, src != nil
		}
	}
	return s.anthropicSelectSource(w, chatBody, bare, c)
}

// tryAnthropicBound 用已有绑定解析渠道
//
// 返回 (src, model, handled)：handled=true 表示已写出错误响应。
// 绑定不可用（渠道/账号/额度/积分/限流/权限任一不满足）时返回 nil，
// 交回普通调度——**不在这里新开直通路径**。
func (s *Server) tryAnthropicBound(w http.ResponseWriter, bare string, c *app.Client,
	sess app.SessionIdentity) (map[string]any, string, bool) {

	ctx := s.v1SelectCtx(c)
	dec := s.App.ResolveBoundSource(c.KeyID, sess.Fingerprint, bare, sess.MsgCount, ctx)
	if dec.Source != nil {
		return dec.Source, bare, false
	}
	return nil, "", false
}
