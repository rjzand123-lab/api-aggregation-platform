// 本文件由 geminicli_convert.go 按职责拆分而来（原文件超 200 行硬上限）。
package app

import (
	"encoding/json"
	"strings"
)

// GeminiToolDeclarations OpenAI tools → Gemini functionDeclarations
//
// 无工具返回 nil（空数组上游会报 Improperly formed request）。
func GeminiToolDeclarations(tools any) []any {
	list, ok := tools.([]any)
	if !ok || len(list) == 0 {
		return nil
	}
	decls := make([]any, 0, len(list))
	for _, raw := range list {
		t, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		fn, ok := t["function"].(map[string]any)
		if !ok {
			// 兼容扁平 {name, description, parameters} 形状
			if _, has := t["name"]; has {
				fn = t
			} else {
				continue
			}
		}
		name := strings.TrimSpace(strOf(fn, "name"))
		if name == "" {
			continue
		}
		var params any = map[string]any{"type": "OBJECT", "properties": map[string]any{}}
		if p, ok := fn["parameters"]; ok && p != nil {
			if _, isMap := p.(map[string]any); isMap {
				params = GeminiCleanSchema(p)
			}
		} else if p, ok := fn["input_schema"]; ok && p != nil {
			if _, isMap := p.(map[string]any); isMap {
				params = GeminiCleanSchema(p)
			}
		}
		decls = append(decls, map[string]any{
			"name":                 name,
			"description":          truncateString(strOf(fn, "description"), 1024),
			"parametersJsonSchema": params,
		})
	}
	if len(decls) == 0 {
		return nil
	}
	return []any{map[string]any{"functionDeclarations": decls}}
}

// ---------------------------------------------------------------- 响应语义

// geminicliFinishReason Gemini finishReason → OpenAI finish_reason（未列出的按 stop 兜底）
func geminicliFinishReason(fr string, sawTool bool) string {
	if fr == "" {
		return ""
	}
	out := "stop"
	switch fr {
	case "MAX_TOKENS":
		out = "length"
	case "SAFETY", "RECITATION", "BLOCKLIST", "PROHIBITED_CONTENT", "SPII", "MODEL_ARMOR":
		out = "content_filter"
	}
	if out == "stop" && sawTool {
		out = "tool_calls"
	}
	return out
}

// GeminiUnwrap 去掉 Code Assist 的 response 信封；无信封但本身是 Gemini 响应时原样返回
func GeminiUnwrap(j map[string]any) map[string]any {
	if r, ok := j["response"].(map[string]any); ok {
		return r
	}
	if _, ok := j["candidates"]; ok {
		return j
	}
	if _, ok := j["usageMetadata"]; ok {
		return j
	}
	if _, ok := j["promptFeedback"]; ok {
		return j
	}
	return nil
}

// GeminiUsage usageMetadata → OpenAI usage（缺字段补 0，与参考实现一致）
func GeminiUsage(meta map[string]any) map[string]any {
	if meta == nil {
		return nil
	}
	prompt := firstInt(meta, "promptTokenCount")
	out := firstInt(meta, "candidatesTokenCount")
	cached := firstInt(meta, "cachedContentTokenCount")
	total := firstInt(meta, "totalTokenCount")
	if total == 0 && !hasKey(meta, "totalTokenCount") {
		total = prompt + out
	}
	return map[string]any{
		"prompt_tokens":             prompt,
		"completion_tokens":         out,
		"total_tokens":              total,
		"prompt_tokens_details":     map[string]any{"cached_tokens": cached},
		"completion_tokens_details": map[string]any{"reasoning_tokens": firstInt(meta, "thoughtsTokenCount")},
	}
}

// GeminiStreamState 流式转换状态
type GeminiStreamState struct {
	ID        string
	Created   int64
	Model     string
	ToolIndex int
	SawTool   bool
}

// NewGeminiStreamState 初始化流式状态
func NewGeminiStreamState(model string) *GeminiStreamState {
	return &GeminiStreamState{ID: "chatcmpl-" + randomHex(16), Created: nowMs() / 1000, Model: model}
}

// geminiToolDelta 一个 functionCall → OpenAI tool_calls 增量项（序号取自 st，跨 chunk 连续）
func geminiToolDelta(fc map[string]any, st *GeminiStreamState) map[string]any {
	args := fc["args"]
	if args == nil {
		args = map[string]any{}
	}
	id := strings.TrimSpace(strOf(fc, "id"))
	if id == "" {
		id = "call_" + randomHex(12)
	}
	argsStr := ""
	if s, ok := args.(string); ok {
		argsStr = s
	} else if b, err := json.Marshal(args); err == nil {
		argsStr = string(b)
	}
	return map[string]any{
		"index": st.ToolIndex,
		"id":    id,
		"type":  "function",
		"function": map[string]any{
			"name":      strOf(fc, "name"),
			"arguments": argsStr,
		},
	}
}
