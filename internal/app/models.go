// /v1/models 模型列表。
// 详细决策记录已移入知识库与提交说明。
package app

import (
	"sort"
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

// ---- 合并自 models_part2.go ----

// 本文件由 models.go 按职责拆分而来（原文件超 200 行硬上限）。

// ModelsList /v1/models 完整列表
// 详细决策记录已移入知识库与提交说明。
func (a *App) ModelsList(keyType *int, userID *int, tierMask *int, prefer string) []ModelRow {
	now := time.Now().Unix()

	// 1) 遍历可达源，展开为「源 × 模型」出现记录，同时汇总能力并集
	refs, byPubID, capsByPubID, hasCapsEntry := a.modelsCollectRefs(keyType, userID, tierMask)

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
		rows = append(rows, modelBuildRow(ref, now, byPubID, capsByPubID, hasCapsEntry, meta))
	}

	// 3) 思考档位：只在模型确实有声明时输出，未声明不出现该字段
	a.applyEffortLevels(rows)

	// 4) 排序
	sort.SliceStable(rows, func(i, j int) bool {
		return modelRowLess(rows, i, j, prefer)
	})
	return rows
}

// applyEffortLevels 把思考档位并集写回各行
//
// 只在模型确实有声明时输出；未声明时连字段都不出现（前端据此判断「是否支持思考档位」）。
func (a *App) applyEffortLevels(rows []ModelRow) {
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
}

// modelRowLess 列表排序规则：auto 恒第一 → prefer 偏好 → 速度 → ID
//
// prefer=coding 时按 coding_ref 降序（越大越靠前）；
// 其它情况按「免费优先」；两者之后都按 speed_ms 升序（0 表示未测速，排最后）。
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

// ---- 合并自 models_part3.go ----

// 本文件由 models.go 按职责拆分而来（原文件超 200 行硬上限）。

func boolOf2(v any) bool {
	switch x := v.(type) {
	case bool:
		return x
	case int64:
		return x != 0
	}
	return false
}
