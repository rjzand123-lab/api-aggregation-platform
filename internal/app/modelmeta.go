// 模型级标签（model_meta 表）：速度按源、免费/视觉/编程等全局标签以 model_catalog 为准。
//
// 与 PHP common/model-meta.php 对齐：调用方（选源排序、/v1/models）拿到的结构一致。
// 这里只实现数据面需要的字段子集（speed_ms / is_free），其余标签由模型列表接口按需扩展。
package app

import (
	"encoding/json"
	"time"
)

// ModelMeta 模型标签
type ModelMeta struct {
	SpeedMs         int
	IsFree          int
	Vision          int
	Coding          int
	Chat            int
	CodingRef       int
	CodingRefNote   string
	CodingRefAt     string
	CodingManual    int
	EffortJSON      string
	ThinkingMode    int
	Multiplier      *float64
	ContextWindow   *int
	MaxOutputTokens *int
	// 以下三项此前**未从库里读**，导致前端「工具支持 / 上下文模式」两个
	// 下拉永远回显为空（编辑已配置的源时看起来像没保存）。
	// 2026-11-23 补齐：三态（NULL=未知）。
	SupportsTools *int
	ContextMode   *int
	InputBudget   *int
	ProvidersJSON string
}

// ModelMetaAll 全部标签：map[sourceID]map[modelID]*ModelMeta
// 详细决策记录已移入知识库与提交说明。
func (a *App) ModelMetaAll() map[int]map[string]*ModelMeta {
	// 未接数据库或未初始化 L1 缓存时（单测 / 安装向导阶段）返回空表。
	// 与 ModelCapInt 对 a.DB == nil 的处理一致：能力未知是合法状态，不是错误。
	// 改造前这里会解引用 nil 缓存或 nil DB 而 panic，而 ModelMetaAll 位于
	// 请求路径上（ResolveThinkCapability / effectiveThinkingMode / effortJSONCapability）。
	if a == nil || a.l1 == nil || a.DB == nil {
		return map[int]map[string]*ModelMeta{}
	}
	return a.modelMetaCached(a.loadModelMetaAll)
}

// loadModelMetaAll 从库里读全量表（缓存未命中时的回源路径）
func (a *App) loadModelMetaAll() map[int]map[string]*ModelMeta {
	out := map[int]map[string]*ModelMeta{}
	rows, err := a.DB.Query(`SELECT source_id, model_id, speed_ms, is_free, vision, coding, chat,
		coding_ref, coding_ref_note, coding_ref_at, coding_manual, effort_json, thinking_mode,
		multiplier, context_window, max_output_tokens,
		supports_tools, context_mode, input_budget_tokens, providers_json FROM model_meta`)
	if err != nil {
		// 查库失败返回空表且不写缓存（见 modelmeta_cache.go「空结果不写缓存」）
		return out
	}
	catalog := a.ModelCatalogLabels()
	for _, r := range rows {
		sid := intOf(r, "source_id")
		mid := strOf(r, "model_id")
		m := &ModelMeta{
			SpeedMs:       intOf(r, "speed_ms"),
			IsFree:        intOf(r, "is_free"),
			Vision:        intOf(r, "vision"),
			Coding:        intOf(r, "coding"),
			Chat:          intOf(r, "chat"),
			CodingRef:     intOf(r, "coding_ref"),
			CodingRefNote: strOf(r, "coding_ref_note"),
			CodingRefAt:   strOf(r, "coding_ref_at"),
			CodingManual:  intOf(r, "coding_manual"),
			EffortJSON:    strOf(r, "effort_json"),
			ProvidersJSON: strOf(r, "providers_json"),
			ThinkingMode:  intOf(r, "thinking_mode"),
		}
		if v, ok := r["multiplier"]; ok && v != nil {
			if f, ok := toFloat(v); ok {
				m.Multiplier = &f
			}
		}
		if v, ok := r["context_window"]; ok && v != nil {
			n := intOf(r, "context_window")
			m.ContextWindow = &n
		}
		if v, ok := r["max_output_tokens"]; ok && v != nil {
			n := intOf(r, "max_output_tokens")
			m.MaxOutputTokens = &n
		}
		if v, ok := r["supports_tools"]; ok && v != nil {
			n := intOf(r, "supports_tools")
			m.SupportsTools = &n
		}
		if v, ok := r["context_mode"]; ok && v != nil {
			n := intOf(r, "context_mode")
			m.ContextMode = &n
		}
		if v, ok := r["input_budget_tokens"]; ok && v != nil {
			n := intOf(r, "input_budget_tokens")
			m.InputBudget = &n
		}
		// 全局标签以目录为准（目录缺该模型则回退 model_meta 自身值）
		if c, ok := catalog[mid]; ok {
			m.IsFree = c.IsFree
			m.CodingRef = c.CodingRef
			m.CodingManual = c.CodingManual
			if c.HasVision {
				m.Vision = c.Vision
			}
			if c.HasCoding {
				m.Coding = c.Coding
			}
			// 目录是全局口径，chat 仍以 model_meta 为准（目录没有该列）
		}
		if out[sid] == nil {
			out[sid] = map[string]*ModelMeta{}
		}
		out[sid][mid] = m
	}
	return out
}

// CatalogLabel 目录级模型标签
//
// 与 PHP model_meta_catalog_labels() 对齐：目录覆盖 is_free / coding_ref / coding_manual，
// 以及 capabilities JSON 里「明确记录过」的 vision / coding 两个能力键。
// HasVision / HasCoding 表示目录是否真的记录了该能力——未记录时保留 model_meta 原值。
type CatalogLabel struct {
	IsFree       int
	CodingRef    int
	CodingManual int
	Vision       int
	HasVision    bool
	Coding       int
	HasCoding    bool
	Chat         int
}

// ModelCatalogLabels 全局目录标签：map[modelName]CatalogLabel
func (a *App) ModelCatalogLabels() map[string]CatalogLabel {
	// 依赖必须逐项判空（2026-12-06 修）
// 详细决策记录已移入知识库与提交说明。
	if a == nil {
		return map[string]CatalogLabel{}
	}
	if a.l1 != nil {
		if v, ok := a.l1.get("model_catalog_labels"); ok {
			if m, ok := v.(map[string]CatalogLabel); ok {
				return m
			}
		}
	}
	out := map[string]CatalogLabel{}
	if a.DB == nil {
		return out
	}
	rows, err := a.DB.Query("SELECT model_name, is_free, coding_ref, coding_manual, capabilities FROM model_catalog")
	if err == nil {
		for _, r := range rows {
			lbl := CatalogLabel{
				IsFree:       intOf(r, "is_free"),
				CodingRef:    clampInt(intOf(r, "coding_ref"), 0, 100),
				CodingManual: intOf(r, "coding_manual"),
			}
			// capabilities 是 JSON：只有显式记录过的键才覆盖 model_meta
			var caps map[string]any
			if json.Unmarshal([]byte(strOf(r, "capabilities")), &caps) == nil {
				if v, ok := caps["vision"]; ok {
					lbl.HasVision = true
					lbl.Vision = BoolToIntVal(v)
				}
				if v, ok := caps["coding"]; ok {
					lbl.HasCoding = true
					lbl.Coding = BoolToIntVal(v)
				}
			}
			out[strOf(r, "model_name")] = lbl
		}
	}
	a.l1.set("model_catalog_labels", out, 5*time.Second)
	return out
}

// ---- 合并自 modelmeta_part2.go ----

// 本文件由 modelmeta.go 按职责拆分而来（原文件超 200 行硬上限）。

// ModelCatalogAll 目录全量（含 status，供 auto 选模型时排除隐藏模型）
func (a *App) ModelCatalogAll() map[string]map[string]any {
	if v, ok := a.l1.get("model_catalog_all"); ok {
		if m, ok := v.(map[string]map[string]any); ok {
			return m
		}
	}
	out := map[string]map[string]any{}
	rows, err := a.DB.Query("SELECT * FROM model_catalog")
	if err == nil {
		for _, r := range rows {
			out[strOf(r, "model_name")] = r
		}
	}
	a.l1.set("model_catalog_all", out, 5*time.Second)
	return out
}

func toFloat(v any) (float64, bool) {
	switch x := v.(type) {
	case float64:
		return x, true
	case int64:
		return float64(x), true
	case string:
		var f float64
		if err := json.Unmarshal([]byte(x), &f); err == nil {
			return f, true
		}
	}
	return 0, false
}

// clampInt 夹紧到 [lo, hi]
func clampInt(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}
