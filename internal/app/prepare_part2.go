// 本文件由 prepare.go 按职责拆分而来（原文件超 200 行硬上限）。
package app

import (
	"strings"
)

// normalizeToolsDict 归一化字典格式 {name: {description, inputSchema:{jsonSchema}}}
func normalizeToolsDict(dict map[string]any) []any {
	out := make([]any, 0, len(dict))
	for name, defRaw := range dict {
		def, ok := defRaw.(map[string]any)
		if !ok {
			continue
		}
		var params any
		if in, ok := def["inputSchema"].(map[string]any); ok {
			if js, ok := in["jsonSchema"]; ok {
				if jm, ok := js.(map[string]any); ok {
					if _, hasType := jm["type"]; hasType {
						params = ToolParametersFix(jm)
					}
				}
			}
		}
		if params == nil {
			params = emptyObject{"type": "object", "properties": emptyObject{}}
		}
		out = append(out, map[string]any{
			"type": "function",
			"function": map[string]any{
				"name":        name,
				"description": toStr(def["description"]),
				"parameters":  params,
			},
		})
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// NormalizeReasoningEffort 通用 reasoning_effort 归一化
//
// 只对非反代渠道调用：反代渠道（workbuddy/trae）必须原样透传，
// 否则「档位实测」测出的值在真实请求里传不过去。
func NormalizeReasoningEffort(body map[string]any) {
	raw, ok := body["reasoning_effort"]
	if !ok {
		return
	}
	s, ok := raw.(string)
	if !ok {
		return // 非字符串：PHP 也原样保留（不是 string 就 return body）
	}
	e := strings.ToLower(strings.TrimSpace(s))
	switch e {
	case "low", "medium", "high", "xhigh", "none":
		return
	}
	alias := map[string]string{
		"max": "xhigh", "maximum": "xhigh", "absolute": "xhigh",
		"min": "low", "minimum": "low", "off": "none",
	}
	if v, ok := alias[e]; ok {
		body["reasoning_effort"] = v
		return
	}
	delete(body, "reasoning_effort")
}

// MaxOutputTokensCap 最大输出 token 上限（超出截断）
const MaxOutputTokensCap = 65536

// CapMaxOutputTokens 三种 max_tokens 写法一并收敛。
// 历史实现只截断 max_tokens，而不少客户端发 max_completion_tokens，被原样透传后上游 400。
func CapMaxOutputTokens(body map[string]any) {
	for _, field := range []string{"max_tokens", "max_completion_tokens", "max_output_tokens"} {
		v, ok := body[field]
		if !ok || v == nil {
			continue
		}
		if n, ok := toIntStrict(v); ok && n > MaxOutputTokensCap {
			body[field] = MaxOutputTokensCap
		}
	}
}

// PrepareUpstreamRequest 请求预处理总入口
//
// src 用于取协议与 thinking 模式；client 用于取密钥级开关。
func (a *App) PrepareUpstreamRequest(body map[string]any, src map[string]any, model string, client *Client) map[string]any {
	out, _ := a.PrepareUpstreamRequestEx(body, src, model, client)
	return out
}
