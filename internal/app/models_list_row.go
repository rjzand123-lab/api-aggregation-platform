// /v1/models 列表装配（阶段 2）：把单个模型引用构建成对外 ModelRow。
//
// 从 models_part2.go 的 ModelsList 抽出（原函数 205 行，超 50 行硬上限）。
// 这里集中处理 PHP v1/models.php 的 capabilities 三条分支与 labels 字段规则，
// 改动前务必对照 PHP 原逻辑——字段名与分支顺序都是前端/客户端契约。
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

// modelBuildCapability 按 PHP 的三条分支构造 capabilities
//
// capabilities 严格照 PHP 的三条分支（v1/models.php:92-114）：
//  1. 该模型在上游能力清单里有条目 → 输出完整四键（reasoning/tools/json_mode/vision）
//  2. 无条目，但本模型在 model_meta 里有记录 → 输出 {"vision": bool}
//     注意：即便 vision 为 false 也要输出（PHP 无条件建数组再赋值），
//     漏掉这一条会让「meta 存在但 vision=false」的模型少一个字段
//  3. 既无条目也无 meta → 不输出 capabilities 字段
func modelBuildCapability(hasCaps bool, union map[string]bool, m *ModelMeta, visionAny bool) map[string]any {
	if hasCaps {
		return map[string]any{
			"reasoning": union["reasoning"],
			"tools":     union["tools"],
			"json_mode": union["json_mode"],
			"vision":    union["vision"] || visionAny,
		}
	}
	if m != nil {
		return map[string]any{"vision": visionAny}
	}
	if visionAny {
		return map[string]any{"vision": true}
	}
	return nil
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

// modelBuildRow 把一条模型引用装配成完整的 ModelRow
func modelBuildRow(
	ref srcModelRef,
	now int64,
	byPubID map[string][]srcModelRef,
	capsByPubID map[string]map[string]bool,
	hasCapsEntry map[string]bool,
	meta map[int]map[string]*ModelMeta,
) ModelRow {
	row := ModelRow{
		ID:      ref.pubID,
		Object:  "model",
		Created: now,
		OwnedBy: "api-gateway",
		sid:     ref.srcID,
		mid:     ref.model,
	}

	// 跨源并集：vision 与四类能力
	visionAny := modelVisionAny(byPubID, meta, ref.pubID, ref.model)

	m := meta[ref.srcID][ref.model]
	row.Capability = modelBuildCapability(hasCapsEntry[ref.pubID], capsByPubID[ref.pubID], m, visionAny)
	row.Labels = modelBuildLabels(m, visionAny)

	// meta 存在时能力里的 vision 还要再兜一次（与 PHP 一致）
	if m != nil {
		if row.Capability != nil {
			row.Capability["vision"] = row.Capability["vision"] == true || m.Vision == 1 || visionAny
		} else if m.Vision == 1 {
			row.Capability = map[string]any{"vision": true}
		}
	}
	return row
}
