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
	// 使缓存失效：ModelMetaAll 有 L1(5s) + Redis(永久) 两层，不失效会让
	// 刚保存的值读不到（Redis 层没有过期兜底，必须主动删）
	a.ModelMetaInvalidate()
	return nil
}

// 能力字段的合法上下限（2026-12-09 管理端校验审计 #7）
//
// 为什么要有上限而不只是「拒绝负数」：这些值直接参与请求裁剪与计费，
// 一个 int 边界值（如 context_window=2^62）会让 contextbudget 的
// 加减法溢出成负数，表现为「所有请求都被判超限」；而 multiplier 为 0
// 或负数会让 CrossModelMultiplier 的分项倍率归零/为负（billing_unit.go:81-84
// 调用后 Normalize 只兜 0 不兜负），等于白送或反向计费。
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
