// 从 /v1/models 自动解析上游能力声明
//
// 实测发现（2026-11-23）：大多数上游的 /v1/models **确实会返回能力说明**，
// 而且信息量比我们原先解析的多得多。问题只在于各家格式不统一：
//
//	OpenRouter 风格（日日新 / token.sensenova.cn）：
//	  "supported_features": ["tools","json_mode","reasoning"]
//	  "supported_sampling_parameters": ["temperature","stop"]
//	  "input_modalities": ["text","image"]
//	  "context_length": 1048576
//	  "max_output_length": 65536
//
//	聚合器风格（AMD / openrouter 代理）：
//	  "providers":[{"reasoning":false,"tools":false,"vision":true,"streaming":false,
//	                "parallelToolCalls":false}]
//	  "architecture":{"input_modalities":["text","image"]}
//	  "context_length":0, "supported_parameters":[], "structured_outputs":false
//
//	极简风格（moss / 魔塔 / 超算 / 讯飞）：
//	  {"id":"...","object":"model","owned_by":"..."}  ← 完全没有能力字段
//
// 因此策略是「能解析就解析，解析不到就靠探测兜底」：
//   - 有声明 → 直接用（免费、零请求成本）
//   - 没声明 → 走 ProbeThinkCapability 等行为探测（有成本但准确）
//
// 本文件只负责「解析声明」，不做任何网络请求。
package app

import (
	"strings"
)

// ModelsDeclCaps 从 /v1/models 的一条模型记录里解析出的能力声明
//
// 字段都用指针/零值区分「明确声明为 false」与「没有声明」——
// 这个区别很重要：明确 false 表示上游说它不支持，
// 没声明表示未知（需要行为探测）。
type ModelsDeclCaps struct {
	// Reasoning 是否支持思考（对应语义：思考开关）
	Reasoning *bool
	// Tools 是否支持函数调用
	Tools *bool
	// JSONMode 是否支持结构化输出
	JSONMode *bool
	// Vision 是否支持图片输入
	Vision *bool
	// ContextLength 上下文窗口（token）
	ContextLength int
	// MaxOutputLength 最大输出 token
	MaxOutputLength int
	// ThinkForm 该上游用哪种思考字段形态（声明里有线索时给出）
	//
	// 判定依据：supported_features / supported_parameters 里出现
	// reasoning_effort / thinking / enable_thinking 等字样。
	ThinkForm thinkFieldForm
	// SampledParams 上游声明支持的采样参数（temperature / top_p / stop …）
	SampledParams []string
}

// Any 是否解析到任何能力信息
func (c ModelsDeclCaps) Any() bool {
	return c.Reasoning != nil || c.Tools != nil || c.JSONMode != nil ||
		c.Vision != nil || c.ContextLength > 0 || c.MaxOutputLength > 0 ||
		c.ThinkForm != ""
}

// ParseModelDecl 解析一条 /v1/models 记录
//
// 兼容实测见到的三种风格（见文件头）。未识别的字段一律留空（= 未知），
// 绝不把「没声明」误判成「不支持」。
func ParseModelDecl(raw map[string]any) ModelsDeclCaps {
	out := ModelsDeclCaps{}
	if raw == nil {
		return out
	}

	// ---- 1) OpenRouter 风格：supported_features / supported_parameters
	feats := strListOf(raw["supported_features"])
	for _, f := range feats {
		switch strings.ToLower(f) {
		case "reasoning":
			out.Reasoning = boolPtr(true)
		case "tools", "tool_calling", "function_calling":
			out.Tools = boolPtr(true)
		case "json_mode", "structured_outputs", "json_schema":
			out.JSONMode = boolPtr(true)
		case "vision", "image_input":
			out.Vision = boolPtr(true)
		}
	}
	params := strListOf(raw["supported_parameters"])
	if len(params) > 0 {
		out.SampledParams = params
		for _, p := range params {
			// 从参数名推断思考字段形态
			switch strings.ToLower(p) {
			case "reasoning_effort", "reasoning":
				if out.ThinkForm == "" {
					out.ThinkForm = FormReasoningEffort
				}
				if out.Reasoning == nil {
					out.Reasoning = boolPtr(true)
				}
			case "thinking", "thinking_budget", "thinking_token_budget":
				if out.ThinkForm == "" {
					out.ThinkForm = FormThinkingObject
				}
				if out.Reasoning == nil {
					out.Reasoning = boolPtr(true)
				}
			case "enable_thinking":
				if out.ThinkForm == "" {
					out.ThinkForm = FormEnableThinking
				}
				if out.Reasoning == nil {
					out.Reasoning = boolPtr(true)
				}
			}
		}
	}

	// ---- 2) 聚合器风格：providers[0] 里逐项声明
	if provs, ok := raw["providers"].([]any); ok && len(provs) > 0 {
		if p0, ok := provs[0].(map[string]any); ok {
			if v, ok := boolOfAny(p0["reasoning"]); ok && out.Reasoning == nil {
				out.Reasoning = boolPtr(v)
			}
			if v, ok := boolOfAny(p0["tools"]); ok && out.Tools == nil {
				out.Tools = boolPtr(v)
			}
			// 该风格把 vision 放在 providers 里
			if v, ok := boolOfAny(p0["vision"]); ok && out.Vision == nil {
				out.Vision = boolPtr(v)
			}
		}
	}
	// 聚合器还有一种平行写法：providers: {reasoning:true|false} 的 map 形态
	if pmap, ok := raw["providers"].(map[string]any); ok {
		if v, ok := boolOfAny(pmap["reasoning"]); ok && out.Reasoning == nil {
			out.Reasoning = boolPtr(v)
		}
	}

	// ---- 3) 直接布尔字段（部分上游直接放在顶层）
	if v, ok := boolOfAny(raw["supports_reasoning"]); ok && out.Reasoning == nil {
		out.Reasoning = boolPtr(v)
	}
	if v, ok := boolOfAny(raw["supports_tools"]); ok && out.Tools == nil {
		out.Tools = boolPtr(v)
	}
	if v, ok := boolOfAny(raw["json_output"]); ok && out.JSONMode == nil {
		out.JSONMode = boolPtr(v)
	}

	// ---- 4) 模态数组（两种摆放位置）
	for _, key := range []string{"input_modalities"} {
		if list := strListOf(raw[key]); len(list) > 0 && out.Vision == nil {
			for _, m := range list {
				if strings.EqualFold(m, "image") || strings.EqualFold(m, "vision") {
					out.Vision = boolPtr(true)
					break
				}
			}
		}
	}
	if arch, ok := raw["architecture"].(map[string]any); ok && out.Vision == nil {
		if list := strListOf(arch["input_modalities"]); len(list) > 0 {
			for _, m := range list {
				if strings.EqualFold(m, "image") || strings.EqualFold(m, "vision") {
					out.Vision = boolPtr(true)
					break
				}
			}
		}
	}

	// ---- 5) 长度信息
	out.ContextLength = intOf(raw, "context_length")
	if out.ContextLength == 0 {
		out.ContextLength = intOf(raw, "context_window")
	}
	out.MaxOutputLength = intOf(raw, "max_output_length")
	if out.MaxOutputLength == 0 {
		out.MaxOutputLength = intOf(raw, "max_output_tokens")
	}

	return out
}

// boolPtr 布尔指针辅助
func boolPtr(v bool) *bool { return &v }

// boolOfAny 把任意形态转 bool（只认真布尔与 "true"/"false" 字符串）
//
// 返回 ok=false 表示无法判定（调用方据此保留「未知」而不是当 false）。
func boolOfAny(v any) (bool, bool) {
	switch t := v.(type) {
	case bool:
		return t, true
	case string:
		switch strings.ToLower(strings.TrimSpace(t)) {
		case "true", "yes", "1":
			return true, true
		case "false", "no", "0":
			return false, true
		}
	}
	return false, false
}

// strListOf 把 []any / []string 归一成 []string（忽略非字符串项）
func strListOf(v any) []string {
	switch t := v.(type) {
	case []any:
		out := make([]string, 0, len(t))
		for _, x := range t {
			if s, ok := x.(string); ok && s != "" {
				out = append(out, s)
			}
		}
		return out
	case []string:
		return t
	case string:
		if t != "" {
			return []string{t}
		}
	}
	return nil
}

// ThinkCapabilityFromDecl 由 /v1/models 声明推导思考能力
//
// 返回 ok=false 表示声明里没有足够信息，调用方应改为行为探测。
//
// 注意：声明能告诉我们「支持思考」和「用哪个字段」，但**无法告诉我们
// 能不能关闭思考**（实测 moss 声明里没有任何线索，却明确拒绝关闭）。
// 因此 CanDisable 一律留 false，交由行为探测或运行时学习补齐——
// 这是刻意保守：宁可多试一次，也不要误判成「能关」然后给客户端错结果。
func ThinkCapabilityFromDecl(decl ModelsDeclCaps) (ThinkCapability, bool) {
	if decl.Reasoning == nil && decl.ThinkForm == "" {
		return ThinkCapability{}, false
	}
	cap := ThinkCapability{}
	if decl.ThinkForm != "" {
		cap.Form = decl.ThinkForm
	} else {
		// 声明说支持思考但没说形态：按最通用的推断
		cap.Form = FormThinkingObject
	}
	if decl.Reasoning != nil {
		cap.DefaultOn = *decl.Reasoning
	}
	// CanDisable 故意不设 true（见函数注释）
	return cap, cap.Known()
}

// boolVal 指针布尔 → 值（nil 视为 false）
func boolVal(v *bool) bool {
	return v != nil && *v
}
