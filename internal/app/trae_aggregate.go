// Trae 非流式聚合：整段 Trae SSE → chat.completion JSON。
//
// 对应 PHP common/trae-aggregate.php trae_completion_from_sse()。
//
// 为什么需要：Trae 上游**恒为 SSE**（即使客户端要非流式），
// 所以非流式请求必须在这里把整段事件流聚合成一个完整响应。
// 早期 Go 实现漏了这一步，非流式请求会把原始 Trae SSE 帧直接吐给客户端
// （实测：返回 event:progress_notice / event:metadata 等帧，完全不是 OpenAI 形状）。
package app

import (
	"encoding/json"
	"regexp"
	"sort"
	"strings"
	"time"
)

// TraeParseFrame 解析一个 SSE 帧（event: / data: 多行）
//
// 返回 (event名, data对象或原始串)；无 data 时返回 nil。
func TraeParseFrame(frame string) (string, any) {
	event := "message"
	var lines []string
	for _, line := range strings.Split(strings.ReplaceAll(frame, "\r\n", "\n"), "\n") {
		if strings.HasPrefix(line, "event:") {
			event = strings.TrimSpace(line[6:])
		} else if strings.HasPrefix(line, "data:") {
			lines = append(lines, strings.TrimLeft(line[5:], " "))
		}
	}
	raw := strings.Join(lines, "\n")
	if raw == "" {
		return event, nil
	}
	var j any
	if json.Unmarshal([]byte(raw), &j) != nil {
		return event, raw
	}
	return event, j
}

// TraeSanitizeText 去掉内嵌的函数调用标记
func TraeSanitizeText(text string) string {
	if !strings.Contains(text, "<|FunctionCallBegin|>") {
		return text
	}
	// 去掉成对的标记块，再删未闭合的尾部残留（与 PHP 两条 preg_replace 等价）
	out := reTraeFuncCallBlock.ReplaceAllString(text, "")
	out = reTraeFuncCallOpen.ReplaceAllString(out, "")
	return out
}

// TraeNormalizeToolCalls 上游 tool_calls → OpenAI function 形状
//
// 分片规则：id/type/name 非空才下发，arguments 恒保留（含空串）。
func TraeNormalizeToolCalls(raw []any, sawToolCall *bool) []map[string]any {
	out := []map[string]any{}
	for _, tc := range raw {
		tcm, ok := tc.(map[string]any)
		if !ok {
			continue
		}
		var fc map[string]any
		if v, ok := tcm["function_call"].(map[string]any); ok {
			fc = v
		} else if v, ok := tcm["function"].(map[string]any); ok {
			fc = v
		}
		entry := map[string]any{
			"index": intOf(tcm, "index"),
		}
		if id := strOf(tcm, "id"); id != "" {
			entry["id"] = id
		}
		if typ := strOf(tcm, "type"); typ != "" {
			entry["type"] = typ
		}
		fn := map[string]any{}
		if name := strings.TrimSpace(strOf(fc, "name")); name != "" {
			fn["name"] = name
		}
		// arguments 恒保留（含空串）
		args := ""
		if v, ok := fc["arguments"]; ok {
			if s, isStr := v.(string); isStr {
				args = s
			} else {
				if b, err := json.Marshal(v); err == nil {
					args = string(b)
				}
			}
		}
		fn["arguments"] = args
		entry["function"] = fn
		out = append(out, entry)
		*sawToolCall = true
	}
	return out
}

// TraeErrorText 从 error 事件里取可读文案
func TraeErrorText(data any) string {
	m, ok := data.(map[string]any)
	if !ok {
		if s, ok := data.(string); ok {
			return s
		}
		return ""
	}
	for _, k := range []string{"message", "msg", "error_message", "reason"} {
		if v := strOf(m, k); v != "" {
			return v
		}
	}
	// 业务码兜底
	if code := intOf(m, "code"); code != 0 {
		return "业务码 " + itoa(code)
	}
	return ""
}

// TraeCompletionFromSSE 非流式：把整段 Trae SSE 聚合成 chat.completion JSON
//
// 与 PHP trae_completion_from_sse 逐行对齐：
//   - 正文经 TraeSanitizeText 清洗（去函数标记）
//   - reasoning_content 累加
//   - tool_calls 按 index 合并（arguments 追加）
//   - token_usage 事件 → usage
//   - error 事件：有正文时附到正文尾部，无正文时整体报错
func TraeCompletionFromSSE(raw string, modelHint string) []byte {
	id := "chatcmpl-trae-" + randomHex(16)
	created := time.Now().Unix()
	content := ""
	reasoning := ""
	toolCalls := map[int]map[string]any{}
	finish := "stop"
	var usage map[string]any
	errText := ""
	lastErrorHint := ""
	sawToolCall := false

	// 末尾可能没有尾随空行（被截断的流尤其常见），补一个分隔保证最后一帧被解析
	text := raw
	if !strings.HasSuffix(text, "\n\n") {
		text += "\n\n"
	}

	for _, frame := range strings.Split(text, "\n\n") {
		if strings.TrimSpace(frame) == "" {
			continue
		}
		event, data := TraeParseFrame(frame)
		if data == nil {
			continue
		}
		switch event {
		case "output":
			m, ok := data.(map[string]any)
			if !ok {
				continue
			}
			reasoning += strOf(m, "reasoning_content")
			if rawText := strOf(m, "response"); rawText != "" {
				content += TraeSanitizeText(rawText)
			}
			if tcs, ok := m["tool_calls"].([]any); ok && len(tcs) > 0 {
				for _, call := range TraeNormalizeToolCalls(tcs, &sawToolCall) {
					idx := intOf(call, "index")
					if _, exists := toolCalls[idx]; !exists {
						toolCalls[idx] = call
					} else {
						// arguments 追加
						prev := toolCalls[idx]["function"].(map[string]any)
						cur := call["function"].(map[string]any)
						prev["arguments"] = strOf(prev, "arguments") + strOf(cur, "arguments")
					}
				}
			}
		case "token_usage":
			m, ok := data.(map[string]any)
			if !ok {
				continue
			}
			usage = map[string]any{
				"prompt_tokens":     intOf(m, "prompt_tokens"),
				"completion_tokens": intOf(m, "completion_tokens"),
				"total_tokens":      intOf(m, "total_tokens"),
			}
		case "error":
			msg := TraeErrorText(data)
			lastErrorHint = msg
			content += "\n\n[Trae 错误] " + msg
		case "done":
			if m, ok := data.(map[string]any); ok {
				if sawToolCall {
					finish = "tool_calls"
				} else if fr := strOf(m, "finish_reason"); fr != "" {
					finish = fr
				}
			}
		}
	}

	if lastErrorHint != "" && strings.TrimSpace(content) == "" {
		errText = lastErrorHint
	}
	if errText != "" {
		b, _ := json.Marshal(map[string]any{
			"error": map[string]any{
				"message": errText,
				"type":    "upstream_error",
				"code":    "trae_upstream",
			},
		})
		return b
	}

	msg := map[string]any{"role": "assistant", "content": content}
	if reasoning != "" {
		msg["reasoning_content"] = reasoning
	}
	if len(toolCalls) > 0 {
		// 按 index 排序后输出
		idxList := make([]int, 0, len(toolCalls))
		for i := range toolCalls {
			idxList = append(idxList, i)
		}
		sort.Ints(idxList)
		ordered := make([]any, 0, len(idxList))
		for _, i := range idxList {
			ordered = append(ordered, toolCalls[i])
		}
		msg["tool_calls"] = ordered
	}

	resp := map[string]any{
		"id":      id,
		"object":  "chat.completion",
		"created": created,
		"model":   modelHint,
		"choices": []any{map[string]any{
			"index":         0,
			"message":       msg,
			"finish_reason": finish,
		}},
	}
	if usage != nil {
		resp["usage"] = usage
	}
	b, _ := json.Marshal(resp)
	return b
}

// Trae 函数调用标记正则
//
// 上游会在正文里内嵌 <|FunctionCallBegin|>...<|FunctionCallEnd|> 块，
// 客户端不该看到这些标记。
var (
	reTraeFuncCallBlock = regexp.MustCompile(`(?s)<\|FunctionCallBegin\|>.*?<\|FunctionCallEnd\|>`)
	reTraeFuncCallOpen  = regexp.MustCompile(`(?s)<\|FunctionCallBegin\|>.*$`)
)
