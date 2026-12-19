// 会话绑定优先的选源（2026-11-30 整改 · 第五部分）
// 详细决策记录已移入知识库与提交说明。
package httpsrv

import (
	"aiapigo/internal/app"
	"net/http"
	"strings"
)

// boundSelectOutcome 绑定优先选源的结果
type boundSelectOutcome struct {
	// Source 选中的源（nil = 未命中绑定，需普通调度）
	Source map[string]any
	// Model 匹配到的模型名
	Model string
	// Route 命中的绑定
	Route *app.SessionRoute
	// MigrateReason 绑定不可用的原因
	MigrateReason string
	// LegacyConflict 旧键跨渠道冲突
	LegacyConflict bool
	// Handled 已经写出响应（错误路径），调用方应 return
	Handled bool
}

// chatSelectBound 尝试用会话绑定直接决定渠道
//
// fingerprint/msgCount 由调用方从请求推导（见 sessionHeaders / SessionFingerprint）。
func (s *Server) chatSelectBound(w http.ResponseWriter, r *http.Request, body map[string]any,
	c *app.Client, fingerprint string, msgCount int) boundSelectOutcome {

	if fingerprint == "" || !s.App.SessionAffinityEnabled(nil) && !s.appAnyAffinity() {
		return boundSelectOutcome{}
	}
	rawModel, _ := body["model"].(string)
	bare, tier := s.App.SplitModelPrefix(rawModel)
	if bare == "" || strings.EqualFold(bare, "auto") {
		// auto 模式不参与绑定：它本身就要「随机换模型」，
		// 与「固定组合」的产品规则冲突。保留原有 auto 语义。
		return boundSelectOutcome{}
	}
	if tier != nil {
		// 带档位前缀时语义是「在指定档位里选」，绑定可能跨档位 → 不强行套用
		return boundSelectOutcome{}
	}

	ctx := app.SelectCtx{
		KeyType:       c.KeyType,
		UserID:        c.UserID,
		TierMask:      &c.EffectiveTierMask,
		ExtraTierMask: c.ExtraOnlyTierMask(),
		RelayAllowed:  c.RelayAllowed,
	}
	dec := s.App.ResolveBoundSource(c.KeyID, fingerprint, bare, msgCount, ctx)
	if dec.LegacyConflict {
		return boundSelectOutcome{LegacyConflict: true}
	}
	if dec.Source != nil {
		return boundSelectOutcome{Source: dec.Source, Model: bare, Route: dec.Route}
	}
	if dec.Route != nil && dec.MigrateReason != "" {
		return boundSelectOutcome{Route: dec.Route, MigrateReason: dec.MigrateReason}
	}
	return boundSelectOutcome{}
}

// appAnyAffinity 是否存在任何源开启了会话粘性
// 详细决策记录已移入知识库与提交说明。
func (s *Server) appAnyAffinity() bool {
	for _, src := range s.App.SourcesForUser(nil) {
		if s.App.SessionAffinityEnabled(src) {
			return true
		}
	}
	return false
}

// ---- 合并自 chat_select_bound_part2.go ----

// 绑定优先选源的 handler 侧接线（2026-11-30 整改 · 第六部分）
//
// 本文件把 app.ResolveBoundSource 接进 chatSelectSource，
// 并负责「绑定不可用 → 受控迁移」的第一步：先在同渠道内换账号，
// 只有在原渠道整体不可用时才交给普通调度换渠道。

// tryBoundSource 尝试用会话绑定决定渠道
// 详细决策记录已移入知识库与提交说明。
func (s *Server) tryBoundSource(w http.ResponseWriter, r *http.Request, body map[string]any,
	c *app.Client, sess app.SessionIdentity) boundSelectOutcome {

	if sess.Fingerprint == "" {
		return boundSelectOutcome{}
	}
	return s.chatSelectBound(w, r, body, c, sess.Fingerprint, sess.MsgCount)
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
