// 本文件由 qoder_stream.go 按职责拆分而来（原文件超 200 行硬上限）。
package app

import (
	"encoding/json"
	"strings"
	"time"
)

// qoderMergeChunk 合并一个 chunk 到聚合器（非流式用）：正文/思考链/tool_calls/用量
func qoderMergeChunk(chunk map[string]any, acc map[string]any) {
	if v, ok := chunk["id"]; ok && v != nil {
		acc["id"] = strAny(v)
	}
	if v, ok := chunk["model"]; ok && v != nil {
		acc["model"] = strAny(v)
	}
	if v, ok := chunk["created"]; ok && v != nil {
		acc["created"] = firstInt(chunk, "created")
	}
	if u, ok := chunk["usage"].(map[string]any); ok {
		// 累加用量：Qoder 的 usage 是**累计值**（每个 chunk 都带到目前为止的总量），
		// 不是增量。所以这里必须「取最新」而不是「相加」——相加会把用量翻好几倍。
		//
		// 历史缺陷（2026-11-27）：原来只是 acc["usage"] = u 直接覆盖，
		// 而 acc 初始为 nil map 且从不清空，末尾 out["usage"] 只在
		// acc["usage"] 是 map 时才写出。上游若把 usage 放在**最后一个** chunk，
		// 覆盖本身没问题；但一旦某个 chunk 的 usage 是 null/缺失，
		// 聚合结果就整块丢掉，日志里 token 全 0。
		cur, _ := acc["usage"].(map[string]any)
		merged := map[string]any{}
		for k, v := range cur {
			merged[k] = v
		}
		for k, v := range u {
			// 0 不覆盖已有正值：上游部分字段缺失时别把已知数字抹成 0
			if f, ok := toFloat(v); ok && f == 0 {
				if old, ok2 := toFloat(merged[k]); ok2 && old > 0 {
					continue
				}
			}
			merged[k] = v
		}
		acc["usage"] = merged
	}
	choices, ok := chunk["choices"].([]any)
	if !ok || len(choices) == 0 {
		return
	}
	choice, ok := choices[0].(map[string]any)
	if !ok {
		return
	}
	delta, _ := choice["delta"].(map[string]any)
	for _, k := range []string{"content", "reasoning_content"} {
		if v, ok := delta[k].(string); ok && v != "" {
			acc[k] = strAny(acc[k]) + v
		}
	}
	if tcs, ok := delta["tool_calls"].([]any); ok {
		calls, _ := acc["tool_calls"].([]any)
		for i, raw := range tcs {
			tc, ok := raw.(map[string]any)
			if !ok {
				continue
			}
			idx := qoderToolSlotIndex(tc, i, len(calls))
			if idx < 0 {
				// 槽位已到上限（0..maxQoderToolCallIdx 全占满），丢弃多余分片，
				// 绝不无界扩容（见 qoderToolSlotIndex 注释）。
				continue
			}
			for len(calls) <= idx {
				calls = append(calls, map[string]any{
					"id": "", "type": "function",
					"function": map[string]any{"name": "", "arguments": ""},
				})
			}
			slot, _ := calls[idx].(map[string]any)
			fn, _ := slot["function"].(map[string]any)
			if v, ok := tc["id"]; ok {
				slot["id"] = strAny(slot["id"]) + strAny(v)
			}
			if f, ok := tc["function"].(map[string]any); ok {
				if v, ok := f["name"]; ok {
					fn["name"] = strAny(fn["name"]) + strAny(v)
				}
				if v, ok := f["arguments"]; ok {
					fn["arguments"] = strAny(fn["arguments"]) + strAny(v)
				}
			}
		}
		acc["tool_calls"] = calls
	}
	if fr := strOf(choice, "finish_reason"); fr != "" {
		acc["finish_reason"] = fr
	}
}

// QoderCompletionFromSSE 非流式：把整段 Qoder SSE 聚合成一个 chat.completion JSON 字符串
func QoderCompletionFromSSE(raw string) string {
	acc := map[string]any{
		"id": "", "model": "", "created": time.Now().Unix(), "usage": nil,
		"content": "", "reasoning_content": "", "tool_calls": []any{}, "finish_reason": "stop",
	}
	normalized := strings.ReplaceAll(raw, "\r\n", "\n")
	errMsg := ""
	for _, frame := range strings.Split(normalized, "\n\n") {
		if strings.TrimSpace(frame) == "" {
			continue
		}
		ev := QoderUnwrapEvent(QoderFrameData(frame))
		if ev.Kind == "done" {
			break
		}
		if ev.Kind == "error" {
			errMsg = ev.Message
			if errMsg == "" {
				errMsg = "Qoder 上游返回错误"
			}
			break
		}
		if ev.Kind == "chunk" {
			qoderMergeChunk(ev.Chunk, acc)
		}
	}
	if errMsg != "" {
		// 上游把业务错误藏在 HTTP 200 的信封里；非流式也必须让客户端看见，不能伪装成空回复
		b, _ := json.Marshal(map[string]any{
			"error": map[string]any{
				"message": errMsg, "type": "upstream_error", "code": "qoder_upstream",
			},
		})
		return string(b)
	}
	message := map[string]any{"role": "assistant", "content": strAny(acc["content"])}
	if rc := strAny(acc["reasoning_content"]); rc != "" {
		message["reasoning_content"] = rc
	}
	if calls, ok := acc["tool_calls"].([]any); ok && len(calls) > 0 {
		message["tool_calls"] = calls
	}
	id := "chatcmpl-" + sanitizeID(strAny(acc["id"]))
	if strAny(acc["id"]) == "" {
		id = "chatcmpl-" + randomHex(16)
	}
	out := map[string]any{
		"id":      id,
		"object":  "chat.completion",
		"created": acc["created"],
		"model":   strAny(acc["model"]),
		"choices": []any{map[string]any{
			"index":         0,
			"message":       message,
			"finish_reason": acc["finish_reason"],
		}},
	}
	if u, ok := acc["usage"].(map[string]any); ok {
		out["usage"] = u
	}
	b, err := json.Marshal(out)
	if err != nil {
		return raw
	}
	return string(b)
}

// sanitizeID 只保留 [A-Za-z0-9_-]
func sanitizeID(s string) string {
	var sb strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		ok := c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '_' || c == '-'
		if ok {
			sb.WriteByte(c)
		}
	}
	return sb.String()
}

// intFromAny 宽松取 int
func intFromAny(v any) int {
	switch x := v.(type) {
	case float64:
		return int(x)
	case int64:
		return int(x)
	case int:
		return x
	case string:
		return atoiSafe(x)
	}
	return 0
}
