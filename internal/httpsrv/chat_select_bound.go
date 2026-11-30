// 会话绑定优先的选源（2026-11-30 整改 · 第五部分）
//
// ## 插入点
//
// chatSelectSource（chat_select.go:18）在 family 分支里直接调
// SelectFamilyModel → SourceCandidates 排序 → cands[0]。
// 排序在「读绑定」之前发生，导致已绑定会话随渠道排序迁移。
//
// 本文件提供 chatSelectBound，在走普通调度**之前**先试绑定：
//
//	绑定可用 → 直接返回原渠道 + 原账号，完全不看排序
//	绑定不可用 → 返回迁移原因，调用方走普通调度并更新绑定
//	无绑定 → 返回空，调用方走普通调度
//
// ## 与旧逻辑的关系
//
// 旧的两层结构（渠道层 SourceCandidates + 账号层 prepareKeyCandidates）
// 完全保留，只是把「渠道层的入口」多了一个前置分支。
// 账号层的粘性（prepareKeyCandidates 里的 orderKeysBySession）
// 在本改造后成为「绑定命中后的二次确认」：
// 渠道已由绑定决定，账号也应命中同一个 keyID。
package httpsrv

import (
	"net/http"
	"strings"

	"aiapigo/internal/app"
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
//
// 为什么需要：SessionAffinityEnabled(nil) 只读全局开关，
// 而生产里粘性是**按源**配置的（源 79 开、源 9 关）。
// 若只看全局开关（生产为 0），绑定优先逻辑会被整体跳过，
// 于是「源 79 已开启粘性」的会话仍然随排序迁移——与产品规则冲突。
//
// 因此这里改为「只要有任意一个源开启，就启用绑定优先」。
func (s *Server) appAnyAffinity() bool {
	for _, src := range s.App.SourcesForUser(nil) {
		if s.App.SessionAffinityEnabled(src) {
			return true
		}
	}
	return false
}
