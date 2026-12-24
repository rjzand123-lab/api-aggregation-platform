// /v1/models 模型列表：公共模型 + 可达渠道的上游明细与一致能力。
package app

import (
	"sort"
	"time"
)

// ModelUpstream 一个公共模型在某可达渠道上的上游明细
type ModelUpstream struct {
	Provider      string         `json:"provider,omitempty"`
	Channel       string         `json:"channel,omitempty"`
	ChannelID     int            `json:"channel_id,omitempty"`
	UpstreamModel string         `json:"upstream_model"`
	Capabilities  map[string]any `json:"capabilities,omitempty"`
}

// ModelRow 模型列表行
type ModelRow struct {
	ID         string          `json:"id"`
	Object     string          `json:"object"`
	Created    int64           `json:"created"`
	OwnedBy    string          `json:"owned_by"`
	Capability map[string]any  `json:"capabilities,omitempty"`
	Labels     map[string]any  `json:"labels,omitempty"`
	ReasonLvls []string        `json:"reasoning_effort_levels,omitempty"`
	Upstreams  []ModelUpstream `json:"upstreams,omitempty"`

	// 内部字段（序列化时自动忽略）
	sid int
	mid string
}

// srcModelRef 一次「源 × 公共模型」出现记录
type srcModelRef struct {
	srcID   int
	model   string
	pubName string
	pubID   string
	tier    int
	src     map[string]any
	id      ModelIdentity
}

// ModelsList /v1/models 完整列表
func (a *App) ModelsList(keyType *int, userID *int, tierMask *int, prefer string) []ModelRow {
	now := time.Now().Unix()

	// 1) 遍历可达源，展开为「源 × 公共模型」引用
	refs, byPubID := a.modelsCollectRefs(keyType, userID, tierMask)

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
		ups := a.modelsBuildUpstreams(byPubID[ref.pubID])
		rows = append(rows, buildModelRow(ref, now, byPubID, ups, meta))
	}

	// 3) 思考档位：只在模型确实有声明时输出，未声明不出现该字段
	a.applyEffortLevels(rows)

	// 4) 排序
	sort.SliceStable(rows, func(i, j int) bool {
		return modelRowLess(rows, i, j, prefer)
	})
	return rows
}

// applyEffortLevels 把思考档位写回各行；顶层 capabilities 分歧（nil）时不强行创建
func (a *App) applyEffortLevels(rows []ModelRow) {
	effort := a.EffortUnion(rows)
	for i := range rows {
		if lv, ok := effort[rows[i].ID]; ok {
			rows[i].ReasonLvls = lv
			if rows[i].Capability != nil {
				rows[i].Capability["reasoning"] = true
			}
		}
	}
}

// modelRowLess 列表排序规则：auto 恒第一 → prefer 偏好 → 速度 → ID
func modelRowLess(rows []ModelRow, i, j int, prefer string) bool {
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
