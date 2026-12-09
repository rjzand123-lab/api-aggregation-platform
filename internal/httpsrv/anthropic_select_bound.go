// /v1/messages 的绑定优先选源（2026-12-09）
//
// ## 为什么需要单独一层
//
// 改造前 handleAnthropicMessages 直接调 anthropicSelectSource，而它内部
// 只有 PickRandomSource / PickSource，**没有任何绑定优先分支**
// （设计文档 §1.4）。后果不只是「首轮」：
//
//   - 每一次 /v1/messages 请求，首选渠道都不看已有绑定；
//   - 后续 failover 才可能读到全局绑定，成功后把绑定**迁移**到
//     这次随机选中的新渠道（failover_attempt.go 的成功收尾）。
//
// 于是「开了会话粘性，用 Anthropic 协议的客户端仍会换渠道」。
//
// ## 为什么不直接复用 chatSelectBound
//
// chatSelectBound 从 body["model"] 里自己拆档位前缀，且假定 body 是 chat
// 形状。这里已经拿到了 bare/tier，再拆一次等于两处口径。本文件只做
// 「把已有结论接进 ResolveBoundSource」，判定仍全部由 app 层完成。
//
// ## 例外必须保留
//
// auto 模式（本身就要随机换模型）与带档位前缀（语义是「在指定档位里选」）
// 都不参与绑定——这与 chat 端点的既有语义完全一致（chat_select_bound.go）。
package httpsrv

import (
	"net/http"
	"strings"

	"aiapigo/internal/app"
)

// anthropicBindEligible 本次请求是否允许走绑定优先
//
// 三个例外与 chat 端点严格同口径（chat_select_bound.go）：
//   - auto：本身就要随机换模型，与「固定组合」冲突；
//   - 带档位前缀：语义是「在指定档位里选」，绑定可能跨档位；
//   - 无指纹：识别不出会话，没有可用的绑定键。
//
// 抽成函数是为了让测试直接验证**同一份**判据，而不是在测试里复写一遍。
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

	ctx := app.SelectCtx{
		KeyType: c.KeyType, UserID: c.UserID, TierMask: &c.EffectiveTierMask,
		RelayAllowed: c.RelayAllowed, ExtraTierMask: c.ExtraOnlyTierMask(),
	}
	dec := s.App.ResolveBoundSource(c.KeyID, sess.Fingerprint, bare, sess.MsgCount, ctx)
	if dec.Source != nil {
		return dec.Source, bare, false
	}
	return nil, "", false
}
