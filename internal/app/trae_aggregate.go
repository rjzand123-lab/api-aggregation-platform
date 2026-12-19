// Trae 非流式聚合：整段 Trae SSE → chat.completion JSON。
// 详细决策记录已移入知识库与提交说明。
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
// 详细决策记录已移入知识库与提交说明。
func TraeNormalizeToolCalls(raw []any, sawToolCall *bool, ids map[int]string) []map[string]any {
	if ids == nil {
		ids = map[int]string{}
	}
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
		idx := intOf(tcm, "index")
		entry := map[string]any{
			"index": idx,
		}
		// id：上游给了就用，没给就按 index 兜底生成（见函数注释）
		id := strOf(tcm, "id")
		if id != "" {
			ids[idx] = id
		} else if saved, ok := ids[idx]; ok {
			id = saved
		} else {
			id = "call_trae_" + randomHex(16)
			ids[idx] = id
		}
		entry["id"] = id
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
	if code := intOf(m, "code"); code == 3004 || code == 4011 || code == 4017 {
		return "Trae 上游限流（code " + Itoa(code) + "）"
	}
	// 业务码兜底
	if code := intOf(m, "code"); code != 0 {
		return "业务码 " + Itoa(code)
	}
	return ""
}

// ---- 合并自 trae_aggregate_part2.go ----

// 本文件由 trae_aggregate.go 按职责拆分而来（原文件超 200 行硬上限）。

// TraeCompletionFromSSE 非流式：把整段 Trae SSE 聚合成 chat.completion JSON
// 详细决策记录已移入知识库与提交说明。
func TraeCompletionFromSSE(raw string, modelHint string) []byte {
	id := "chatcmpl-trae-" + randomHex(16)
	created := time.Now().Unix()
	content := ""
	reasoning := ""
	toolCalls := map[int]map[string]any{}
	// toolIDs 跨帧记忆 tool_call id：上游首片不带 id 时兜底生成一次，
	// 后续分片沿用同一值，保证合并后 tool_calls[].id 非空且唯一
	//（空 id 会让下游客户端无法把 tool 结果配对回调用，见 TraeNormalizeToolCalls 注释）
	toolIDs := map[int]string{}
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
				for _, call := range TraeNormalizeToolCalls(tcs, &sawToolCall, toolIDs) {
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
			// 缓存字段必须一起带上（2026-12-11）：上游 token_usage 事件本来就
			// 有 cache_read_input_tokens，此前只取三个基础字段，于是非流式请求的
			// cached_tokens 也恒为 0。与流式路径共用 usageOfMap，避免两处口径漂移。
			if u := usageOfMap(m); u != nil {
				usage = map[string]any{
					"prompt_tokens":     u.Prompt,
					"completion_tokens": u.Completion,
					"total_tokens":      u.Total,
				}
				if u.Cached > 0 {
					usage["prompt_tokens_details"] = map[string]any{"cached_tokens": u.Cached}
				}
			}
		case "error":
			msg := TraeErrorText(data)
			lastErrorHint = msg
			// 只记录错误，**不拼进 content**（2026-11-26 修）
			// 详细决策记录已移入知识库与提交说明。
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

	// 上游发了 error 帧 → 一律判失败，即使之前已经流出了部分正文。
	// 详细决策记录已移入知识库与提交说明。
	if lastErrorHint != "" {
		errText = lastErrorHint
		if partial := strings.TrimSpace(content); partial != "" {
			errText += "（错误前已输出：" + TruncRunes(partial, 200) + "）"
		}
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
