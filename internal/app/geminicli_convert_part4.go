// 本文件由 geminicli_convert.go 按职责拆分而来（原文件超 200 行硬上限）。
package app

import (
	"encoding/json"
)

// GeminiDeltaFromResponse 一份 Gemini 响应（已拆信封）→ delta / finish_reason
//
// 工具调用序号跨 chunk 累加（OpenAI 客户端按 index 合并增量），存于 st。
// 返回 (delta, finish, hasPart)
func GeminiDeltaFromResponse(resp map[string]any, st *GeminiStreamState) (map[string]any, string, bool) {
	var cand map[string]any
	if cands, ok := resp["candidates"].([]any); ok && len(cands) > 0 {
		cand, _ = cands[0].(map[string]any)
	}
	if cand == nil {
		cand = map[string]any{}
	}
	content := ""
	reasoning := ""
	tools := make([]any, 0, 2)
	hasPart := false

	var parts []any
	if c, ok := cand["content"].(map[string]any); ok {
		parts, _ = c["parts"].([]any)
	}
	for _, raw := range parts {
		p, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		if txt, ok := p["text"]; ok {
			hasPart = true
			s, _ := txt.(string)
			if b, _ := p["thought"].(bool); b {
				reasoning += s
			} else {
				content += s
			}
		}
		if fc, ok := p["functionCall"].(map[string]any); ok {
			hasPart = true
			tools = append(tools, geminiToolDelta(fc, st))
			st.ToolIndex++
		}
		// Gemini 3 会先回只带 thoughtSignature 的 part；记为「收到过内容」，避免整段流被判空
		if _, ok := p["thoughtSignature"]; ok {
			hasPart = true
		}
		if _, ok := p["thought_signature"]; ok {
			hasPart = true
		}
	}
	if len(tools) > 0 {
		st.SawTool = true
	}
	finish := geminicliFinishReason(strOf(cand, "finishReason"), st.SawTool)

	delta := map[string]any{}
	if content != "" {
		delta["content"] = content
	}
	if reasoning != "" {
		delta["reasoning_content"] = reasoning
	}
	if len(tools) > 0 {
		delta["tool_calls"] = tools
	}
	return delta, finish, hasPart
}

// GeminiChatChunk 合成一个 chat.completion.chunk 的 SSE 帧
func GeminiChatChunk(st *GeminiStreamState, delta map[string]any, finish any, usage map[string]any) string {
	var deltaVal any = delta
	if len(delta) == 0 {
		deltaVal = map[string]any{}
	}
	obj := map[string]any{
		"id":      st.ID,
		"object":  "chat.completion.chunk",
		"created": st.Created,
		"model":   st.Model,
		"choices": []any{map[string]any{
			"index":         0,
			"delta":         deltaVal,
			"finish_reason": finish,
		}},
	}
	if usage != nil {
		obj["usage"] = usage
	}
	b, err := json.Marshal(obj)
	if err != nil {
		return ""
	}
	return "data: " + string(b) + "\n\n"
}

// GeminiStreamFrame 处理一帧已拼好的 data 文本；出错写 streamErr 并返回空串
func GeminiStreamFrame(payload string, st *GeminiStreamState, streamErr *string) string {
	if payload == "" || payload == "[DONE]" {
		return ""
	}
	var j map[string]any
	if json.Unmarshal([]byte(payload), &j) != nil || j == nil {
		return ""
	}
	if e, ok := j["error"].(map[string]any); ok {
		msg := strOf(e, "message")
		if msg == "" {
			msg = "未知错误"
		}
		*streamErr = "Gemini 上游返回错误：" + msg
		return ""
	}
	resp := GeminiUnwrap(j)
	if resp == nil {
		return ""
	}
	delta, finish, hasPart := GeminiDeltaFromResponse(resp, st)
	var usage map[string]any
	if meta, ok := resp["usageMetadata"].(map[string]any); ok {
		usage = GeminiUsage(meta)
	}
	if !hasPart && finish == "" && usage == nil {
		return ""
	}
	var finishVal any
	if finish != "" {
		finishVal = finish
	}
	return GeminiChatChunk(st, delta, finishVal, usage)
}

// GeminiStreamConverter Code Assist SSE → OpenAI chat SSE 转换器
//
// 按行缓冲（上游给的是任意切块，半帧要留到下一块），空行才是事件边界。
type GeminiStreamConverter struct {
	buf       string
	dataLines []string
	pend      int // dataLines 累计字节数（用于缓冲上限判定，见 stream_limits.go）
	st        *GeminiStreamState
	streamErr string
}

// NewGeminiStreamConverter 构造转换器
func NewGeminiStreamConverter(model string) *GeminiStreamConverter {
	return &GeminiStreamConverter{st: NewGeminiStreamState(model)}
}
