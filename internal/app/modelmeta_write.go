// model_meta 的写入路径（2026-11-24 新增）
// 详细决策记录已移入知识库与提交说明。
package app

import (
	"encoding/json"
	"strings"
)

// ModelMetaInput 单个模型的能力入参（前端 model_meta[modelID] 的形状）
//
// 所有字段都用指针/可空类型表达三态：nil = 未配置（存 NULL），
// 不是 0——0 与「未知」在能力语义上完全不同（如 context_window=0 是
// 「不裁剪」，NULL 是「不知道」）。
type ModelMetaInput struct {
	IsFree          *int
	Vision          *int
	Coding          *int
	Chat            *int
	SpeedMs         *int
	CodingRef       *int
	CodingRefNote   *string
	Multiplier      *float64
	EffortJSON      *string
	ThinkingMode    *int
	ContextWindow   *int
	MaxOutputTokens *int
	SupportsTools   *int
	ContextMode     *int
	InputBudget     *int
	ProvidersJSON   *string
}

// ModelMetaSave 保存某源某模型的能力字段（有则更新，无则插入）
// 详细决策记录已移入知识库与提交说明。
func (a *App) ModelMetaSave(sourceID int, modelID string, in ModelMetaInput) error {
	if sourceID <= 0 || modelID == "" {
		return nil
	}
	// 能力字段范围收敛（2026-12-09 管理端校验审计 #7）：
	// 此前这四个字段是 IntPtrOf/floatPtrOf 原样入库，写入层没有任何上下限。
	// 放在 ModelMetaSave 入口而不是 ModelMetaSaveMap：本函数是唯一的写库口
	// （另一处调用 thinking_cap_persist.go:39 只写 effort_json），
	// 在这里夹紧能覆盖全部未来调用方，不必逐个记住。
	in = in.clamped()
	// 先把该行确保存在（只写主键，其它列走默认值）
	if _, _, err := a.DB.Exec(
		`INSERT INTO model_meta (source_id, model_id) VALUES (?, ?)
		 ON DUPLICATE KEY UPDATE model_id = model_id`, sourceID, modelID); err != nil {
		return err
	}
	// 再按「传了才写」的方式逐个更新。用一条语句完成，避免多次往返。
	var effortJSON any
	if in.EffortJSON != nil {
		effortJSON = *in.EffortJSON
	}
	var providersJSON any
	if in.ProvidersJSON != nil {
		providersJSON = *in.ProvidersJSON
	}
	_, _, err := a.DB.Exec(
		`UPDATE model_meta SET
		    is_free            = COALESCE(?, is_free),
		    vision             = COALESCE(?, vision),
		    coding             = COALESCE(?, coding),
		    chat               = COALESCE(?, chat),
		    speed_ms           = COALESCE(?, speed_ms),
		    coding_ref         = COALESCE(?, coding_ref),
		    coding_ref_note    = COALESCE(?, coding_ref_note),
		    multiplier         = COALESCE(?, multiplier),
		    effort_json        = COALESCE(?, effort_json),
		    thinking_mode      = COALESCE(?, thinking_mode),
		    context_window     = COALESCE(?, context_window),
		    max_output_tokens  = COALESCE(?, max_output_tokens),
		    supports_tools     = COALESCE(?, supports_tools),
		    context_mode       = COALESCE(?, context_mode),
		    input_budget_tokens= COALESCE(?, input_budget_tokens),
		    providers_json     = COALESCE(?, providers_json)
		 WHERE source_id = ? AND model_id = ?`,
		in.IsFree, in.Vision, in.Coding, in.Chat, in.SpeedMs,
		in.CodingRef, in.CodingRefNote, in.Multiplier, effortJSON, in.ThinkingMode,
		in.ContextWindow, in.MaxOutputTokens, in.SupportsTools, in.ContextMode, in.InputBudget,
		providersJSON,
		sourceID, modelID)
	if err != nil {
		return err
	}
	// 使缓存失效：ModelMetaAll 有 L1(5s) + Redis(永久) 两层，不失效会让
	// 刚保存的值读不到（Redis 层没有过期兜底，必须主动删）
	a.ModelMetaInvalidate()
	return nil
}

// 能力字段的合法上下限（2026-12-09 管理端校验审计 #7）
// 详细决策记录已移入知识库与提交说明。
const (
	// maxModelContextWindow 上下文窗口上限（token）。当前最大真实窗口约 200 万，
	// 留 5 倍余量给未来模型，同时挡住 int 边界值。
	maxModelContextWindow = 10000000
	// maxModelOutputTokens 单次输出上限（token）。已知最大约 128K。
	maxModelOutputTokens = 1000000
	// maxModelInputBudget 实测输入预算上限（token），与窗口同量级。
	maxModelInputBudget = 10000000
	// maxModelMultiplier 跨模型倍率上限。正常业务倍率在 0.05~20 之间，
	// 1000 已是「明显配置错了」的量级，只挡荒唐值。
	maxModelMultiplier = 1000
)

// clamped 把能力字段夹进合法范围（nil 保持 nil：nil = 未配置，语义不同）
func (in ModelMetaInput) clamped() ModelMetaInput {
	if in.Multiplier != nil {
		v := *in.Multiplier
		if v <= 0 {
			// 0/负数没有业务含义：倍率 1 表示「不跨档加价」，是最安全的回落。
			v = 1
		}
		if v > maxModelMultiplier {
			v = maxModelMultiplier
		}
		in.Multiplier = &v
	}
	in.ContextWindow = clampTokenPtr(in.ContextWindow, maxModelContextWindow)
	in.MaxOutputTokens = clampTokenPtr(in.MaxOutputTokens, maxModelOutputTokens)
	in.InputBudget = clampTokenPtr(in.InputBudget, maxModelInputBudget)
	return in
}

// clampTokenPtr token 量级字段：负数归 0（0 的语义是「不裁剪/不限」，
// 见 ModelMetaInput 的类型注释），超大值夹到上限。
func clampTokenPtr(p *int, max int) *int {
	if p == nil {
		return nil
	}
	v := *p
	if v < 0 {
		v = 0
	}
	if v > max {
		v = max
	}
	return &v
}

// ModelMetaSaveMap 批量保存（入参是前端 model_meta 的原始 map）
//
// 前端提交形状：{"模型ID": {"context_window": 128000, "supports_tools": 1, ...}}
// 只处理能识别的字段；无法解析的项跳过而不整体失败（避免一个坏项
// 让整次保存回滚）。
func (a *App) ModelMetaSaveMap(sourceID int, raw map[string]any) {
	if sourceID <= 0 || len(raw) == 0 {
		return
	}
	for modelID, v := range raw {
		m, ok := v.(map[string]any)
		if !ok || modelID == "" {
			continue
		}
		in := ModelMetaInput{
			IsFree:          IntPtrOf(m, "is_free"),
			Vision:          IntPtrOf(m, "vision"),
			Coding:          IntPtrOf(m, "coding"),
			Chat:            IntPtrOf(m, "chat"),
			SpeedMs:         IntPtrOf(m, "speed_ms"),
			CodingRef:       IntPtrOf(m, "coding_ref"),
			CodingRefNote:   strPtrOf(m, "coding_ref_note"),
			Multiplier:      floatPtrOf(m, "multiplier"),
			EffortJSON:      strPtrOf(m, "effort_json"),
			ThinkingMode:    IntPtrOf(m, "thinking_mode"),
			ContextWindow:   IntPtrOf(m, "context_window"),
			MaxOutputTokens: IntPtrOf(m, "max_output_tokens"),
			SupportsTools:   IntPtrOf(m, "supports_tools"),
			ContextMode:     IntPtrOf(m, "context_mode"),
			InputBudget:     IntPtrOf(m, "input_budget_tokens"),
			ProvidersJSON:   providersJSONPtrOf(m),
		}
		if err := a.ModelMetaSave(sourceID, modelID, in); err != nil {
			// 单项失败不阻断其它模型
			continue
		}
	}
}

// strPtrOf 取字符串字段；缺失/null 返回 nil

// providersJSONPtrOf 接收前端 providers 字符串数组或 JSON 字符串，统一为 JSON 数组文本。
func providersJSONPtrOf(m map[string]any) *string {
		v, ok := m["providers"]
		if !ok || v == nil {
			return nil
		}
		switch x := v.(type) {
		case []any:
			arr := make([]string, 0, len(x))
			for _, it := range x {
				if s, ok := it.(string); ok {
					s = strings.TrimSpace(s)
					if s != "" && len(s) <= 80 {
						arr = append(arr, s)
					}
				}
			}
			if len(arr) == 0 {
				return nil
			}
			if b, err := json.Marshal(arr); err == nil {
				s := string(b)
				return &s
			}
		case string:
			var arr []string
			if json.Unmarshal([]byte(x), &arr) == nil && len(arr) > 0 {
				if b, err := json.Marshal(arr); err == nil {
					s := string(b)
					return &s
				}
			}
		}
		return nil
	}
// 对象（map）会被序列化成 JSON 字符串：前端 effort_json 传的是对象而非字符串。
func strPtrOf(m map[string]any, k string) *string {
	v, ok := m[k]
	if !ok || v == nil {
		return nil
	}
	switch x := v.(type) {
	case string:
		return &x
	case map[string]any:
		if b, err := json.Marshal(x); err == nil {
			s := string(b)
			return &s
		}
	}
	return nil
}

// floatPtrOf 取浮点字段；缺失/null 返回 nil
func floatPtrOf(m map[string]any, k string) *float64 {
	v, ok := m[k]
	if !ok || v == nil {
		return nil
	}
	switch x := v.(type) {
	case float64:
		return &x
	case int:
		f := float64(x)
		return &f
	case json.Number:
		if f, err := x.Float64(); err == nil {
			return &f
		}
	}
	return nil
}

// ---- 合并自 modelmeta_write_part2.go ----

// 本文件由 modelmeta_write.go 按职责拆分而来（原文件超 200 行硬上限）。

// AutoFillModelLength 用上游声明的长度信息写入 model_meta
// 详细决策记录已移入知识库与提交说明。
func (a *App) AutoFillModelLength(sourceID int, modelID string, ctxLen, maxOut int) {
	if sourceID <= 0 || modelID == "" || (ctxLen <= 0 && maxOut <= 0) {
		return
	}
	// 确保行存在
	if _, _, err := a.DB.Exec(
		`INSERT INTO model_meta (source_id, model_id) VALUES (?, ?)
		 ON DUPLICATE KEY UPDATE model_id = model_id`, sourceID, modelID); err != nil {
		return
	}
	// 覆盖写入，只写探测到的非零值（见函数头注释）
	if ctxLen > 0 {
		a.DB.Exec(`UPDATE model_meta SET context_window = ?
		 WHERE source_id = ? AND model_id = ?`, ctxLen, sourceID, modelID)
	}
	if maxOut > 0 {
		a.DB.Exec(`UPDATE model_meta SET max_output_tokens = ?
		 WHERE source_id = ? AND model_id = ?`, maxOut, sourceID, modelID)
	}
	a.ModelMetaInvalidate()
}

// AutoFillModelLengthIfEmpty 只在 context_window 为空时用上游声明填一次
// 详细决策记录已移入知识库与提交说明。
func (a *App) AutoFillModelLengthIfEmpty(sourceID int, modelID string, ctxLen int) {
	if sourceID <= 0 || modelID == "" || ctxLen <= 0 {
		return
	}
	if _, _, err := a.DB.Exec(
		`INSERT INTO model_meta (source_id, model_id, context_window) VALUES (?, ?, ?)
		 ON DUPLICATE KEY UPDATE context_window = COALESCE(context_window, VALUES(context_window))`,
		sourceID, modelID, ctxLen); err != nil {
		return
	}
	a.ModelMetaInvalidate()
}

// AutoFillModelFlags 用上游声明自动填「工具调用」能力
// 详细决策记录已移入知识库与提交说明。
func (a *App) AutoFillModelFlags(sourceID int, modelID string, tools, reasoning, vision bool) {
	if sourceID <= 0 || modelID == "" {
		return
	}
	if _, _, err := a.DB.Exec(
		`INSERT INTO model_meta (source_id, model_id) VALUES (?, ?)
		 ON DUPLICATE KEY UPDATE model_id = model_id`, sourceID, modelID); err != nil {
		return
	}
	sets := make([]string, 0, 3)
	if tools {
		sets = append(sets, "supports_tools = 1")
	}
	if reasoning {
		sets = append(sets, "supports_reasoning = 1")
	}
	if vision {
		sets = append(sets, "vision = 1")
	}
	if len(sets) == 0 {
		return
	}
	a.DB.Exec(
		`UPDATE model_meta SET `+strings.Join(sets, ", ")+`
		 WHERE source_id = ? AND model_id = ?`, sourceID, modelID)
	a.ModelMetaInvalidate()
}
