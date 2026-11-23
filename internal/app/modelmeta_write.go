// model_meta 的写入路径（2026-11-24 新增）
//
// 背景：source_save 一直**只读不写** model_meta。管理员在源弹窗里填的
// 上下文窗口 / 最大输出 / 工具支持 / 上下文模式 / 倍率 / 别名等，存完
// 再打开弹窗全部回退成空——因为根本没有写过库。
// 实测：库里 82 条 model_meta 记录的能力字段几乎全是 NULL。
package app

import (
	"encoding/json"
)

// ModelMetaInput 单个模型的能力入参（前端 model_meta[modelID] 的形状）
//
// 所有字段都用指针/可空类型表达三态：nil = 未配置（存 NULL），
// 不是 0——0 与「未知」在能力语义上完全不同（如 context_window=0 是
// 「不裁剪」，NULL 是「不知道」）。
type ModelMetaInput struct {
	IsFree        *int
	Vision        *int
	Coding        *int
	Chat          *int
	SpeedMs       *int
	CodingRef     *int
	CodingRefNote *string
	Multiplier    *float64
	EffortJSON    *string
	ThinkingMode  *int
	ContextWindow    *int
	MaxOutputTokens  *int
	SupportsTools    *int
	ContextMode      *int
	InputBudget      *int
}

// ModelMetaSave 保存某源某模型的能力字段（有则更新，无则插入）
//
// 为什么用 INSERT ... ON DUPLICATE KEY UPDATE 而不是先查再插：
// 一条 SQL 完成，并发下不会因为「查完插入时已被别人插入」而报冲突。
// 依赖 model_meta 上 (source_id, model_id) 的唯一索引。
//
// 注意：只更新**非 nil** 的字段（用 COALESCE 式的 CASE 表达），
// 这样上层「只改一个字段」的调用不会把其它字段清空。
func (a *App) ModelMetaSave(sourceID int, modelID string, in ModelMetaInput) error {
	if sourceID <= 0 || modelID == "" {
		return nil
	}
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
		    input_budget_tokens= COALESCE(?, input_budget_tokens)
		 WHERE source_id = ? AND model_id = ?`,
		in.IsFree, in.Vision, in.Coding, in.Chat, in.SpeedMs,
		in.CodingRef, in.CodingRefNote, in.Multiplier, effortJSON, in.ThinkingMode,
		in.ContextWindow, in.MaxOutputTokens, in.SupportsTools, in.ContextMode, in.InputBudget,
		sourceID, modelID)
	if err != nil {
		return err
	}
	// 使缓存失效：ModelMetaAll 有 5s L1 缓存，不失效会让刚保存的值读不到
	a.l1.del("model_meta_all")
	return nil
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
			IsFree:        intPtrOf(m, "is_free"),
			Vision:        intPtrOf(m, "vision"),
			Coding:        intPtrOf(m, "coding"),
			Chat:          intPtrOf(m, "chat"),
			SpeedMs:       intPtrOf(m, "speed_ms"),
			CodingRef:     intPtrOf(m, "coding_ref"),
			CodingRefNote: strPtrOf(m, "coding_ref_note"),
			Multiplier:    floatPtrOf(m, "multiplier"),
			EffortJSON:    strPtrOf(m, "effort_json"),
			ThinkingMode:  intPtrOf(m, "thinking_mode"),
			ContextWindow:    intPtrOf(m, "context_window"),
			MaxOutputTokens:  intPtrOf(m, "max_output_tokens"),
			SupportsTools:    intPtrOf(m, "supports_tools"),
			ContextMode:      intPtrOf(m, "context_mode"),
			InputBudget:      intPtrOf(m, "input_budget_tokens"),
		}
		if err := a.ModelMetaSave(sourceID, modelID, in); err != nil {
			// 单项失败不阻断其它模型
			continue
		}
	}
}


// strPtrOf 取字符串字段；缺失/null 返回 nil
func strPtrOf(m map[string]any, k string) *string {
	v, ok := m[k]
	if !ok || v == nil {
		return nil
	}
	if s, ok := v.(string); ok {
		return &s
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

// AutoFillModelLength 用上游声明的长度信息自动填充 model_meta
//
// 只在「库里还没有值」时写（NULL），绝不覆盖管理员手工填过的值——
// 手工值可能来自实测（如上游声明 128k、实际只收 32k），声明值不可信。
//
// 这是「自动识别上游」的落地点：探测 /models 拿到声明后调用，
// 管理员打开弹窗就能看到已填好的上下文窗口，无需手工录入。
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
	// 只在字段为 NULL 时填：NULL 表示「从未配置」，
	// 用 COALESCE 让已有值优先（COALESCE 返回第一个非 NULL）
	var c, m any
	if ctxLen > 0 {
		c = ctxLen
	}
	if maxOut > 0 {
		m = maxOut
	}
	a.DB.Exec(
		`UPDATE model_meta SET
		    context_window    = COALESCE(context_window, ?),
		    max_output_tokens = COALESCE(max_output_tokens, ?)
		 WHERE source_id = ? AND model_id = ?`, c, m, sourceID, modelID)
	a.l1.del("model_meta_all")
}

// AutoFillModelFlags 用上游声明自动填「工具调用」能力
//
// 只填 NULL（未配置），不覆盖手工值——与 AutoFillModelLength 同一原则。
// reasoning 属于思考形态，已有 ThinkCapability 体系负责，这里不重复写。
func (a *App) AutoFillModelFlags(sourceID int, modelID string, tools, reasoning bool) {
	if sourceID <= 0 || modelID == "" {
		return
	}
	if _, _, err := a.DB.Exec(
		`INSERT INTO model_meta (source_id, model_id) VALUES (?, ?)
		 ON DUPLICATE KEY UPDATE model_id = model_id`, sourceID, modelID); err != nil {
		return
	}
	if tools {
		a.DB.Exec(
			`UPDATE model_meta SET supports_tools = COALESCE(supports_tools, 1)
			 WHERE source_id = ? AND model_id = ?`, sourceID, modelID)
		a.l1.del("model_meta_all")
	}
}
