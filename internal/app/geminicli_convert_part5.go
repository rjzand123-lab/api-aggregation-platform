// 本文件由 geminicli_convert.go 按职责拆分而来（原文件超 200 行硬上限）。
package app

import (
	"encoding/json"
	"strconv"
	"strings"
)

// Feed 喂一块数据，返回要发给客户端的 SSE 文本
func (c *GeminiStreamConverter) Feed(chunk string) string {
	// 缓冲上限：上游持续吐无事件边界（空行）的字节流时不得无界累积（见 stream_limits.go）。
	if c.geminiBufOverflow(chunk) {
		return ""
	}
	c.buf += chunk
	out := strings.Builder{}
	for {
		pos := strings.Index(c.buf, "\n")
		if pos < 0 {
			break
		}
		line := strings.TrimSuffix(c.buf[:pos], "\r")
		c.buf = c.buf[pos+1:]
		if strings.HasPrefix(line, "data:") {
			s := strings.TrimSpace(line[5:])
			c.dataLines = append(c.dataLines, s)
			c.pend += len(s)
			continue
		}
		if strings.TrimSpace(line) != "" || len(c.dataLines) == 0 {
			continue // 空行才是事件边界；event:/id:/注释行按 SSE 规范忽略
		}
		payload := strings.Join(c.dataLines, "\n")
		c.dataLines = c.dataLines[:0]
		c.pend = 0
		out.WriteString(GeminiStreamFrame(payload, c.st, &c.streamErr))
		if c.streamErr != "" {
			c.buf = ""
			c.dataLines = c.dataLines[:0]
			c.pend = 0
			return out.String()
		}
	}
	return out.String()
}

// SSEError 上游业务错误文案（空串表示无错）
func (c *GeminiStreamConverter) SSEError() string { return c.streamErr }

// Finish 流结束时补齐收尾帧（finish_reason + usage）
func (c *GeminiStreamConverter) Finish() string {
	var finish any
	if c.st.SawTool {
		finish = "tool_calls"
	} else {
		finish = "stop"
	}
	return GeminiChatChunk(c.st, map[string]any{}, finish, nil)
}

// GeminiCompletionFromJSON 非流式：Code Assist 响应体 → chat.completion JSON
//
// 无法识别时原样返回（错误体由上层收敛文案）。
func GeminiCompletionFromJSON(raw string, model string) string {
	var j map[string]any
	if json.Unmarshal([]byte(raw), &j) != nil || j == nil {
		return raw
	}
	if _, isErr := j["error"]; isErr {
		return raw
	}
	resp := GeminiUnwrap(j)
	if resp == nil {
		return raw
	}
	if cands, ok := resp["candidates"].([]any); !ok || len(cands) == 0 {
		return raw
	}
	st := NewGeminiStreamState(model)
	delta, finish, _ := GeminiDeltaFromResponse(resp, st)

	message := map[string]any{"role": "assistant", "content": ""}
	if s, ok := delta["content"].(string); ok {
		message["content"] = s
	}
	if s, ok := delta["reasoning_content"].(string); ok {
		message["reasoning_content"] = s
	}
	if calls, ok := delta["tool_calls"].([]any); ok {
		clean := make([]any, 0, len(calls))
		for _, raw := range calls {
			tc, _ := raw.(map[string]any)
			if tc == nil {
				continue
			}
			delete(tc, "index")
			clean = append(clean, tc)
		}
		message["tool_calls"] = clean
	}
	if finish == "" {
		if st.SawTool {
			finish = "tool_calls"
		} else {
			finish = "stop"
		}
	}
	obj := map[string]any{
		"id":      st.ID,
		"object":  "chat.completion",
		"created": st.Created,
		"model":   model,
		"choices": []any{map[string]any{
			"index":         0,
			"message":       message,
			"finish_reason": finish,
		}},
	}
	if meta, ok := resp["usageMetadata"].(map[string]any); ok {
		if usage := GeminiUsage(meta); usage != nil {
			obj["usage"] = usage
		}
	}
	b, err := json.Marshal(obj)
	if err != nil {
		return raw
	}
	return string(b)
}

// hasKey map 是否含某键（区分「值为 0」与「键不存在」）
func hasKey(m map[string]any, k string) bool {
	_, ok := m[k]
	return ok
}

var _ = strconv.Itoa
