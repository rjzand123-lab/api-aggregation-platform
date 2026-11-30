// 绑定优先选源的 handler 侧接线（2026-11-30 整改 · 第六部分）
//
// 本文件把 app.ResolveBoundSource 接进 chatSelectSource，
// 并负责「绑定不可用 → 受控迁移」的第一步：先在同渠道内换账号，
// 只有在原渠道整体不可用时才交给普通调度换渠道。
package httpsrv

import (
	"net/http"

	"aiapigo/internal/app"
)

// tryBoundSource 尝试用会话绑定决定渠道
//
// 三种返回：
//   - Handled=true：已写响应（如无可用源），调用方 return
//   - Source!=nil：绑定命中，直接用它
//   - 其余：未命中绑定或需迁移，调用方继续普通调度
func (s *Server) tryBoundSource(w http.ResponseWriter, r *http.Request, body map[string]any, c *app.Client) boundSelectOutcome {
	fingerprint, msgCount := s.boundFingerprint(r, body)
	if fingerprint == "" {
		return boundSelectOutcome{}
	}
	return s.chatSelectBound(w, r, body, c, fingerprint, msgCount)
}

// boundFingerprint 推导会话指纹与消息数
//
// 与 chatForward 里传 sessionHeaders 的口径一致：
// 取客户端会话头，取不到则用「system + 首条 user」内容哈希兜底。
func (s *Server) boundFingerprint(r *http.Request, body map[string]any) (string, int) {
	sh := sessionHeaders(r)
	fp := app.SessionFingerprint(sh, body)
	return fp, app.MessageCountOf(body)
}

// boundRouteForLog 供后续日志使用：把绑定信息塞进诊断袋
//
// 不在请求路径上做额外 Redis 读——直接用选源阶段已经拿到的结果。
func boundRouteForLog(bag *app.QualityBag, route *app.SessionRoute, migrateReason string, fromLegacy bool) {
	if bag == nil || route == nil {
		return
	}
	m := map[string]any{
		"session_bound_source_id": route.SourceID,
		"session_bound_key_id":    route.KeyID,
		"session_generation":      route.Generation,
	}
	if migrateReason != "" {
		m["session_migrate_reason"] = migrateReason
	}
	if fromLegacy {
		m["session_binding_source"] = "legacy"
	}
	bag.Set(m)
}
