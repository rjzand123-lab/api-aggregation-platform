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
	//
	// 2026-11-24：改用通用扫描器替代逐个字段硬编码。
	// 各上游写法差异极大（context_length / contextLength /
	// context_window_tokens{dev,max} / contextWindow{defaultLength} /
	// max_model_len …），逐个枚举永远漏；扫描器按「键名语义 + 值域」
	// 识别，新增上游只要命中文义就自动生效，不必改代码。
	out.ContextLength = ScanContextWindow(raw)
	out.MaxOutputLength = ScanMaxOutput(raw)

	return out
}
