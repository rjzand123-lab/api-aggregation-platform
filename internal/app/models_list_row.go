// /v1/models 列表装配（阶段 2）：把「公共模型 + upstreams」构建成对外 ModelRow。
package app

import "strings"

// modelVisionAny 判定该对外 ID 是否「任一声明支持视觉」
//
// vision 取「该对外 ID 下任一源」的声明：源配置里的模型名可能与缓存键大小写不同，
// 因此同时检查 byPubID 各候选与全量 meta（PHP 的 model_meta_all 也是按 source+model 全覆盖）。
func modelVisionAny(byPubID map[string][]srcModelRef, meta map[int]map[string]*ModelMeta, pubID, refModel string) bool {
	var visionAny bool
	for _, cand := range byPubID[pubID] {
		if c := meta[cand.srcID][cand.model]; c != nil && c.Vision == 1 {
			visionAny = true
		}
	}
	// 兜底：同一模型名（大小写不敏感）在任意源标了 vision，就认为该对外 ID 支持视觉
	refName := strings.ToLower(refModel)
	for _, models := range meta {
		for mid2, c := range models {
			if c != nil && c.Vision == 1 && strings.ToLower(mid2) == refName {
				visionAny = true
			}
		}
	}
	return visionAny
}

// modelBuildLabels 构造 labels（model_meta 优先，未标注时以 vision 兜底）
func modelBuildLabels(m *ModelMeta, visionAny bool) map[string]any {
	labels := map[string]any{
		"speed_ms": 0, "is_free": false, "vision": visionAny,
		"coding": false, "chat": true,
		"coding_ref": nil, "coding_ref_note": nil, "coding_ref_at": nil,
		"context_window": nil, "max_output_tokens": nil,
	}
	if m == nil {
		return labels
	}
	labels["speed_ms"] = m.SpeedMs
	labels["is_free"] = m.IsFree == 1
	labels["vision"] = visionAny || m.Vision == 1
	labels["coding"] = m.Coding == 1
	labels["chat"] = m.Chat == 1
	if m.CodingRef > 0 {
		labels["coding_ref"] = m.CodingRef
	}
	if m.CodingRefNote != "" {
		labels["coding_ref_note"] = m.CodingRefNote
	}
	if m.CodingRefAt != "" {
		labels["coding_ref_at"] = m.CodingRefAt
	}
	if m.ContextWindow != nil {
		labels["context_window"] = *m.ContextWindow
	}
	if m.MaxOutputTokens != nil {
		labels["max_output_tokens"] = *m.MaxOutputTokens
	}
	return labels
}

// buildModelRow 纯装配函数：模型引用 + upstream 明细 → ModelRow。
// 顶层 capabilities 仅在上游能力一致时输出，分歧时由各 upstream 各自保留。
func buildModelRow(
	ref srcModelRef,
	now int64,
	byPubID map[string][]srcModelRef,
	upstreams []ModelUpstream,
	meta map[int]map[string]*ModelMeta,
) ModelRow {
	row := ModelRow{
		ID:        ref.pubID,
		Object:    "model",
		Created:   now,
		OwnedBy:   "api-gateway",
		Upstreams: upstreams,
		sid:       ref.srcID,
		mid:       ref.model,
	}

	visionAny := modelVisionAny(byPubID, meta, ref.pubID, ref.model)
	m := meta[ref.srcID][ref.model]
	row.Capability = modelTopCapabilities(upstreams)
	row.Labels = modelBuildLabels(m, visionAny)
	return row
}
