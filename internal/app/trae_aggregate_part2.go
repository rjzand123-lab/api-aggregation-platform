// 本文件由 trae_aggregate.go 按职责拆分而来（原文件超 200 行硬上限）。
package app

import (
	"encoding/json"
	"regexp"
	"sort"
	"strings"
	"time"
)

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
			//
			// 原实现是 content += "\n\n[Trae 错误] " + msg。后果：
			// 下方第 98 行的判定是「有错误且 content 为空 → 返回 error 信封」，
			// 而错误文本自己把 content 填满了，该判定永远不成立 →
			// 上游错误被当成**成功的回复内容**返回给调用方。
			//
			// 实测表现（管理端单账号测试）：Trae 账号缺 function 配置时上游回
			//   no function config found for appId=..., function=default
			// 测试按钮却显示「✓ 可用 · deepseek-v4-flash · 74ms · 回复「[Trae 错误] ...」」
			// 即：明明不可用，却被判成可用，还把上游报错原文当成模型回答。
			//
			// 真正的正文（content 事件）照常累加，两者互不干扰。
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
	//
	// 为什么不能「有正文就算成功」（2026-11-26）：错误帧意味着这次生成没有
	// 正常完成，残缺正文对调用方毫无价值，而把它当成功返回会让调用方
	// （尤其是管理端的可用性测试）得到「可用」的错误结论。
	// 部分正文一并放进错误信息里，方便排查时看到「错之前说了什么」。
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
