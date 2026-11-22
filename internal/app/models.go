// /v1/models 模型列表。
//
// 输出格式由 settings.naming_mode 决定：档位前缀（free/xxx）或族前缀（deepseek/xxx）。
// 列表里给什么 ID，客户端就用什么 ID 调用。
//
// 语义严格对齐 PHP v1/models.php：
//   _models_aggregate_caps  —— 同一对外模型 ID 跨源取能力并集
//   _models_build_list      —— 逐源展开模型（auto 恒第一）
//   _models_dedup_and_attach_caps —— 去重 + 挂 labels/capabilities/档位
//   _models_sort_rows       —— auto 第一；coding 倾向按参考分降序，其余免费优先→速度快
package app

import (
	"sort"
	"strings"
	"time"
)

// ModelRow 模型列表行
type ModelRow struct {
	ID         string         `json:"id"`
	Object     string         `json:"object"`
	Created    int64          `json:"created"`
	OwnedBy    string         `json:"owned_by"`
	Capability map[string]any `json:"capabilities,omitempty"`
	Labels     map[string]any `json:"labels,omitempty"`
	ReasonLvls []string       `json:"reasoning_effort_levels,omitempty"`

	// 内部字段（序列化时自动忽略）
	sid int
	mid string
}

// srcModelRef 一次「源 × 模型」出现记录
type srcModelRef struct {
	srcID int
	model string
	pubID string
	tier  int
}

// ModelsList /v1/models 完整列表
func (a *App) ModelsList(keyType *int, userID *int, tierMask *int, prefer string) []ModelRow {
	now := time.Now().Unix()

	// 1) 遍历可达源，展开为「源 × 模型」出现记录，同时汇总能力并集
	var refs []srcModelRef
	byPubID := map[string][]srcModelRef{}
	capsByPubID := map[string]map[string]bool{}
	hasCapsEntry := map[string]bool{}

	for _, src := range a.SourcesForUser(userID) {
		if !a.SourceRouteAllowed(keyType, src, userID, tierMask) {
			continue
		}
		tier := intOf(src, "tier")
		sid := intOf(src, "id")
		caps := a.SourceCaps(sid)
		// PHP 的 _models_aggregate_caps 是遍历「能力缓存里的每个模型」而不是「源配置的模型列表」：
		// 上游 /models 返回的模型集合可能比配置更全（配置只是可调用的子集），
		// 能力并集因此可能包含配置里没有的模型。这里严格照搬，避免能力信息丢失。
		for cm, c := range caps {
			pubID := a.ModelIDForTier(tier, cm)
			if !hasCapsEntry[pubID] {
				hasCapsEntry[pubID] = true
			}
			if capsByPubID[pubID] == nil {
				capsByPubID[pubID] = map[string]bool{}
			}
			if c.Reasoning {
				capsByPubID[pubID]["reasoning"] = true
			}
			if c.Tools {
				capsByPubID[pubID]["tools"] = true
			}
			if c.JSONMode {
				capsByPubID[pubID]["json_mode"] = true
			}
			if c.Vision {
				capsByPubID[pubID]["vision"] = true
			}
		}
		for _, m := range jsonStrings(strOf(src, "models")) {
			if m == "*" {
				continue
			}
			// 模块 F：配了别名的模型，对外 ID 用别名。
			// 于是「日日新 deepseek-flash」与「魔塔 DeepSeek-V4.1-Flash-1017（别名 deepseek-flash）」
			// 在列表里合并成同一个 ID，客户端只看到一条，请求时自动跨上游容灾。
			pubName := m
			if alias := SourceModelAliasOf(src, m); alias != "" {
				pubName = alias
			}
			pubID := a.ModelIDForTier(tier, pubName)
			ref := srcModelRef{srcID: sid, model: m, pubID: pubID, tier: tier}
			refs = append(refs, ref)
			byPubID[pubID] = append(byPubID[pubID], ref)
		}
	}

	// 2) 组装：auto 恒第一，其余按 pubID 去重（保留首次出现顺序）
	rows := make([]ModelRow, 0, len(refs)+1)
	rows = append(rows, ModelRow{ID: "auto", Object: "model", Created: now, OwnedBy: "api-gateway"})

	meta := a.ModelMetaAll()
	seen := map[string]bool{}
	for _, ref := range refs {
		if seen[ref.pubID] {
			continue
		}
		seen[ref.pubID] = true

		row := ModelRow{
			ID:      ref.pubID,
			Object:  "model",
			Created: now,
			OwnedBy: "api-gateway",
			sid:     ref.srcID,
			mid:     ref.model,
		}

		// 跨源并集：vision 与四类能力
		// vision 取「该对外 ID 下任一源」的声明：源配置里的模型名可能与缓存键大小写不同，
		// 因此同时检查 byPubID 各候选与全量 meta（PHP 的 model_meta_all 也是按 source+model 全覆盖）
		var visionAny bool
		for _, cand := range byPubID[ref.pubID] {
			if c := meta[cand.srcID][cand.model]; c != nil && c.Vision == 1 {
				visionAny = true
			}
		}
		// 兜底：同一模型名（大小写不敏感）在任意源标了 vision，就认为该对外 ID 支持视觉
		refName := strings.ToLower(ref.model)
		for _, models := range meta {
			for mid2, c := range models {
				if c != nil && c.Vision == 1 && strings.ToLower(mid2) == refName {
					visionAny = true
				}
			}
		}

		// capabilities 严格照 PHP 的三条分支（v1/models.php:92-114）：
		//   ① 该模型在上游能力清单里有条目 → 输出完整四键（reasoning/tools/json_mode/vision）
		//   ② 无条目，但本模型在 model_meta 里有记录 → 输出 {"vision": bool}
		//      注意：即便 vision 为 false 也要输出（PHP 无条件建数组再赋值），
		//      漏掉这一条会让「meta 存在但 vision=false」的模型少一个字段
		//   ③ 既无条目也无 meta → 不输出 capabilities 字段
		if hasCapsEntry[ref.pubID] {
			union := capsByPubID[ref.pubID]
			row.Capability = map[string]any{
				"reasoning": union["reasoning"],
				"tools":     union["tools"],
				"json_mode": union["json_mode"],
				"vision":    union["vision"] || visionAny,
			}
		} else if meta[ref.srcID][ref.model] != nil {
			row.Capability = map[string]any{"vision": visionAny}
		} else if visionAny {
			row.Capability = map[string]any{"vision": true}
		}

		// labels：model_meta 优先（跨源任一声明即生效），未标注时以 vision 兜底
		m := meta[ref.srcID][ref.model]
		labels := map[string]any{
			"speed_ms": 0, "is_free": false, "vision": visionAny,
			"coding": false, "chat": true,
			"coding_ref": nil, "coding_ref_note": nil, "coding_ref_at": nil,
			"context_window": nil, "max_output_tokens": nil,
		}
		if m != nil {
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
			if row.Capability != nil {
				row.Capability["vision"] = row.Capability["vision"] == true || m.Vision == 1 || visionAny
			} else if m.Vision == 1 {
				row.Capability = map[string]any{"vision": true}
			}
		}
		row.Labels = labels
		rows = append(rows, row)
	}

	// 3) 思考档位：只在模型确实有声明时输出，未声明不出现该字段
	effort := a.EffortUnion(rows)
	for i := range rows {
		if lv, ok := effort[rows[i].ID]; ok {
			rows[i].ReasonLvls = lv
			if rows[i].Capability == nil {
				rows[i].Capability = map[string]any{}
			}
			rows[i].Capability["reasoning"] = true
		}
	}

	// 4) 排序
	sort.SliceStable(rows, func(i, j int) bool {
		if rows[i].ID == "auto" {
			return true
		}
		if rows[j].ID == "auto" {
			return false
		}
		li, lj := rows[i].Labels, rows[j].Labels
		if prefer == "coding" {
			ai, aj := intOf(li, "coding_ref"), intOf(lj, "coding_ref")
			if ai != aj {
				return aj < ai
			}
		} else {
			fi, fj := boolOf2(li["is_free"]), boolOf2(lj["is_free"])
			if fi != fj {
				return fj
			}
		}
		si, sj := intOf(li, "speed_ms"), intOf(lj, "speed_ms")
		if si == 0 && sj == 0 {
			return rows[i].ID < rows[j].ID
		}
		if si == 0 {
			return false
		}
		if sj == 0 {
			return true
		}
		return si < sj
	})
	return rows
}

func boolOf2(v any) bool {
	switch x := v.(type) {
	case bool:
		return x
	case int64:
		return x != 0
	}
	return false
}
