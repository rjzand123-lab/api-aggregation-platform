// chat SSE 文本聚合（非流式响应的归一实现）。
//
// 从 response_normalize.go 拆出（原文件 267 行，超 200 行硬上限）。
//
// 这一段的职责单一：把「本来就是流式帧」的文本压成一个 chat.completion 对象。
// 必须容忍并丢弃：心跳注释行（`: heartbeat`）、命名事件行（event:/id:/retry:）、
// 空 data 帧、[DONE] 哨兵。
//
// 为什么心跳注释必须丢：手机端 App（kotlinx.serialization / Flutter）不实现
// SSE 注释语法，会把 `: heartbeat` 当数据去 JSON.parse，报
//   Unexpected JSON token at offset 0: ... unexpected colon ':' at path: $
// 整条流当场失败，而网关侧看起来一切正常。
//
// 关联：response_normalize.go（调用方 NormalizeNonStream）。
package app

import (
	"encoding/json"
	"strings"
)

// AggregateChatSSE 把一段 chat SSE 文本聚合成非流式 chat.completion
//
// 容忍并丢弃：心跳注释行、命名事件行（event:/id:/retry:）、空 data 帧。
// 正文、tool_calls、finish_reason、usage 全部按出现顺序累加。
//
// 返回 nil 表示没有聚合出任何有效内容（调用方应保留原始响应体，
// 以免把「上游确实返回了奇怪东西」伪装成空成功）。
func AggregateChatSSE(sse, modelHint string) []byte {
	var (
		id      string
		created int64
		model   string
		content strings.Builder
		reason  strings.Builder
		// tool_calls 按 index 聚合，arguments 分片拼接
		toolCalls = map[int]map[string]any{}
		finish    string
		usage     map[string]any
		gotAny    bool
	)

	for _, line := range strings.Split(sse, "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "data:") {
			continue // 心跳注释、命名事件、空行一律跳过
		}
		payload := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		if payload == "" || payload == "[DONE]" {
			continue
		}
		var frame map[string]any
		if json.Unmarshal([]byte(payload), &frame) != nil {
			continue
		}
		gotAny = true

		if v := strOf(frame, "id"); v != "" {
			id = v
		}
		if v := strOf(frame, "model"); v != "" {
			model = v
		}
		if v, ok := frame["created"].(float64); ok {
			created = int64(v)
		}
		// usage 原样保留：上游字段名已是 OpenAI 形状（prompt_tokens 等），
		// 与客户端期望一致，不做二次转换（转换会引入两套口径）。
		if u, ok := frame["usage"].(map[string]any); ok && len(u) > 0 {
			usage = u
		}
		choices, _ := frame["choices"].([]any)
		if len(choices) == 0 {
			continue
		}
		choice, _ := choices[0].(map[string]any)
		if fr := strOf(choice, "finish_reason"); fr != "" {
			finish = fr
		}
		delta, _ := choice["delta"].(map[string]any)
		if delta == nil {
			// 少数上游在非流式里仍用 message 字段
			delta, _ = choice["message"].(map[string]any)
		}
		if delta == nil {
			continue
		}
		content.WriteString(strOf(delta, "content"))
		reason.WriteString(strOf(delta, "reasoning_content"))
		if tcs, ok := delta["tool_calls"].([]any); ok {
			mergeToolCallDeltas(tcs, toolCalls)
		}
	}

	if !gotAny {
		return nil
	}

	msg := map[string]any{"role": "assistant", "content": content.String()}
	if r := reason.String(); r != "" {
		msg["reasoning_content"] = r
	}
	if len(toolCalls) > 0 {
		msg["tool_calls"] = orderedToolCalls(toolCalls)
	}

	if model == "" {
		model = modelHint
	}
	resp := map[string]any{
		"object":  "chat.completion",
		"created": created,
		"model":   model,
		"choices": []any{map[string]any{
			"index":         0,
			"message":       msg,
			"finish_reason": finish,
		}},
	}
	if id != "" {
		resp["id"] = id
	}
	if usage != nil {
		resp["usage"] = usage
	}
	b, err := json.Marshal(resp)
	if err != nil {
		return nil
	}
	return b
}

// mergeToolCallDeltas 把流式 tool_calls 分片按 index 合并
//
// OpenAI 流式协议里同一个 tool_call 会拆成多帧：首帧带 id/name，
// 后续帧只带 arguments 分片。必须按 index 归并，否则会产生多个残缺调用。
func mergeToolCallDeltas(tcs []any, acc map[int]map[string]any) {
	for _, raw := range tcs {
		m, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		idx := intOf(m, "index")
		cur, exists := acc[idx]
		if !exists {
			cur = map[string]any{"index": idx, "type": "function"}
			acc[idx] = cur
		}
		if v := strOf(m, "id"); v != "" {
			cur["id"] = v
		}
		fn, _ := m["function"].(map[string]any)
		if fn == nil {
			continue
		}
		curFn, _ := cur["function"].(map[string]any)
		if curFn == nil {
			curFn = map[string]any{}
			cur["function"] = curFn
		}
		if v := strOf(fn, "name"); v != "" {
			curFn["name"] = v
		}
		curFn["arguments"] = strOf(curFn, "arguments") + strOf(fn, "arguments")
	}
}

// orderedToolCalls 按 index 排序输出
func orderedToolCalls(acc map[int]map[string]any) []any {
	idx := make([]int, 0, len(acc))
	for i := range acc {
		idx = append(idx, i)
	}
	// 简单插入排序：tool_calls 数量极少（通常个位数）
	for i := 1; i < len(idx); i++ {
		for j := i; j > 0 && idx[j] < idx[j-1]; j-- {
			idx[j], idx[j-1] = idx[j-1], idx[j]
		}
	}
	out := make([]any, 0, len(idx))
	for _, i := range idx {
		out = append(out, acc[i])
	}
	return out
}
