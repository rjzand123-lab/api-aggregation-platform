// Anthropic / Responses 流式输出转换的契约测试
//
// 验证目标不是「能跑」，而是「事件名、事件顺序、字段形状」与客户端契约一致：
// Anthropic 客户端按 event 行分派，Responses 客户端按 data.type 分派，
// 任何一个事件名写错，客户端都会静默丢弃该事件（不报错，只是内容缺失）。
package app

import (
	"encoding/json"
	"strings"
	"testing"
)

// sseEvents 把 SSE 文本解析成 [(event, data)] 序列
//
// 只收「带 event: 行」的帧：responses/anthropic 的事件流里，裸的
// `data: [DONE]` 是流终止标记而非事件（它没有 event 行，客户端也不当事件处理）。
func sseEvents(t *testing.T, s string) []struct {
	Event string
	Data  map[string]any
} {
	t.Helper()
	var out []struct {
		Event string
		Data  map[string]any
	}
	for _, frame := range strings.Split(s, "\n\n") {
		frame = strings.TrimSpace(frame)
		if frame == "" {
			continue
		}
		var ev string
		var data string
		for _, line := range strings.Split(frame, "\n") {
			if strings.HasPrefix(line, "event:") {
				ev = strings.TrimSpace(line[6:])
			}
			if strings.HasPrefix(line, "data:") {
				data = strings.TrimSpace(line[5:])
			}
		}
		if ev == "" || data == "" || data == "[DONE]" {
			continue
		}
		var m map[string]any
		if err := json.Unmarshal([]byte(data), &m); err != nil {
			t.Fatalf("data 不是合法 JSON：%v\n%s", err, data)
		}
		out = append(out, struct {
			Event string
			Data  map[string]any
		}{ev, m})
	}
	return out
}

func eventNames(evs []struct {
	Event string
	Data  map[string]any
}) []string {
	names := make([]string, 0, len(evs))
	for _, e := range evs {
		names = append(names, e.Event)
	}
	return names
}

// chatChunk 构造一帧 chat SSE
func chatChunk(v map[string]any) string {
	b, _ := json.Marshal(v)
	return "data: " + string(b) + "\n\n"
}

func TestAnthropicStreamTextOnly(t *testing.T) {
	c := NewAnthropicStreamConverter("test-model")
	var sb strings.Builder
	sb.WriteString(c.Feed(chatChunk(map[string]any{
		"id": "chatcmpl-1", "model": "test-model",
		"choices": []any{map[string]any{
			"index": 0, "delta": map[string]any{"role": "assistant"},
		}},
	})))
	sb.WriteString(c.Feed(chatChunk(map[string]any{
		"choices": []any{map[string]any{
			"index": 0, "delta": map[string]any{"content": "你好"},
		}},
	})))
	sb.WriteString(c.Feed(chatChunk(map[string]any{
		"choices": []any{map[string]any{
			"index": 0, "delta": map[string]any{"content": "世界"},
			"finish_reason": "stop",
		}},
	})))
	sb.WriteString(c.Feed("data: [DONE]\n\n"))
	sb.WriteString(c.Finish())

	evs := sseEvents(t, sb.String())
	names := eventNames(evs)
	want := []string{
		"message_start", "ping",
		"content_block_start", "content_block_delta", "content_block_delta",
		"content_block_stop", "message_delta", "message_stop",
	}
	if strings.Join(names, ",") != strings.Join(want, ",") {
		t.Fatalf("事件序列不符\n得到：%v\n期望：%v", names, want)
	}

	// 首个事件必须是 message_start 且 message.role=assistant
	if evs[0].Data["type"] != "message_start" {
		t.Fatalf("首个事件 type 应为 message_start，得到 %v", evs[0].Data["type"])
	}
	msg, _ := evs[0].Data["message"].(map[string]any)
	if msg["role"] != "assistant" {
		t.Fatalf("message.role 应为 assistant，得到 %v", msg["role"])
	}
	if _, ok := msg["content"].([]any); !ok {
		t.Fatalf("message.content 应为数组")
	}

	// 文本增量应逐字拼接
	var text string
	for _, e := range evs {
		if e.Event == "content_block_delta" {
			d, _ := e.Data["delta"].(map[string]any)
			if d["type"] == "text_delta" {
				text += d["text"].(string)
			}
		}
	}
	if text != "你好世界" {
		t.Fatalf("文本增量拼接应为「你好世界」，得到「%s」", text)
	}

	// stop_reason：stop → end_turn
	for _, e := range evs {
		if e.Event == "message_delta" {
			d, _ := e.Data["delta"].(map[string]any)
			if d["stop_reason"] != "end_turn" {
				t.Fatalf("stop_reason 应为 end_turn，得到 %v", d["stop_reason"])
			}
		}
	}
}

func TestAnthropicStreamThinkingThenText(t *testing.T) {
	c := NewAnthropicStreamConverter("m")
	var sb strings.Builder
	sb.WriteString(c.Feed(chatChunk(map[string]any{
		"choices": []any{map[string]any{
			"index": 0, "delta": map[string]any{"reasoning_content": "思考中"},
		}},
	})))
	sb.WriteString(c.Feed(chatChunk(map[string]any{
		"choices": []any{map[string]any{
			"index": 0, "delta": map[string]any{"content": "答案"},
			"finish_reason": "stop",
		}},
	})))
	sb.WriteString(c.Finish())

	evs := sseEvents(t, sb.String())
	// 必须是 thinking 块先关、text 块再开：两个 content_block_start 与两个 stop
	var starts, stops int
	var blockTypes []string
	for _, e := range evs {
		switch e.Event {
		case "content_block_start":
			starts++
			cb, _ := e.Data["content_block"].(map[string]any)
			blockTypes = append(blockTypes, cb["type"].(string))
		case "content_block_stop":
			stops++
		}
	}
	if starts != 2 || stops != 2 {
		t.Fatalf("应开 2 个块、关 2 个块，得到 start=%d stop=%d\n%v", starts, stops, eventNames(evs))
	}
	if blockTypes[0] != "thinking" || blockTypes[1] != "text" {
		t.Fatalf("块顺序应为 thinking→text，得到 %v", blockTypes)
	}
}

func TestAnthropicStreamToolUse(t *testing.T) {
	c := NewAnthropicStreamConverter("m")
	var sb strings.Builder
	// 工具调用分两帧：首帧带 id/name，第二帧只有 arguments 片段
	sb.WriteString(c.Feed(chatChunk(map[string]any{
		"choices": []any{map[string]any{
			"index": 0, "delta": map[string]any{"tool_calls": []any{
				map[string]any{"index": 0, "id": "call_1",
					"function": map[string]any{"name": "get_weather", "arguments": ""}},
			}},
		}},
	})))
	sb.WriteString(c.Feed(chatChunk(map[string]any{
		"choices": []any{map[string]any{
			"index": 0, "delta": map[string]any{"tool_calls": []any{
				map[string]any{"index": 0,
					"function": map[string]any{"arguments": `{"city":"北京"}`}},
			}},
			"finish_reason": "tool_calls",
		}},
	})))
	sb.WriteString(c.Finish())

	evs := sseEvents(t, sb.String())

	// 只应有一个 tool_use 块（同一 index 不重复开块）
	var toolStarts int
	for _, e := range evs {
		if e.Event == "content_block_start" {
			cb, _ := e.Data["content_block"].(map[string]any)
			if cb["type"] == "tool_use" {
				toolStarts++
				if cb["name"] != "get_weather" {
					t.Fatalf("tool_use.name 应为 get_weather，得到 %v", cb["name"])
				}
				if _, ok := cb["input"].(map[string]any); !ok {
					t.Fatalf("tool_use.input 应为对象（不是数组），得到 %T", cb["input"])
				}
			}
		}
	}
	if toolStarts != 1 {
		t.Fatalf("同一 index 应只开 1 个 tool_use 块，得到 %d", toolStarts)
	}

	// input_json_delta 应携带参数片段
	var partial string
	for _, e := range evs {
		if e.Event == "content_block_delta" {
			d, _ := e.Data["delta"].(map[string]any)
			if d["type"] == "input_json_delta" {
				partial += d["partial_json"].(string)
			}
		}
	}
	if partial != `{"city":"北京"}` {
		t.Fatalf("partial_json 拼接不符，得到 %q", partial)
	}

	// stop_reason：tool_calls → tool_use
	for _, e := range evs {
		if e.Event == "message_delta" {
			d, _ := e.Data["delta"].(map[string]any)
			if d["stop_reason"] != "tool_use" {
				t.Fatalf("stop_reason 应为 tool_use，得到 %v", d["stop_reason"])
			}
		}
	}
}

func TestAnthropicStreamEmptyResponseStillComplete(t *testing.T) {
	// 空响应也必须给出完整事件序列，否则严格客户端会挂起
	c := NewAnthropicStreamConverter("m")
	var sb strings.Builder
	sb.WriteString(c.Feed("data: [DONE]\n\n"))
	sb.WriteString(c.Finish())

	evs := sseEvents(t, sb.String())
	names := eventNames(evs)
	want := []string{"message_start", "ping", "content_block_stop", "message_delta", "message_stop"}
	// 无打开块时 blockClose 是空操作，因此没有 content_block_stop
	want = []string{"message_start", "ping", "message_delta", "message_stop"}
	if strings.Join(names, ",") != strings.Join(want, ",") {
		t.Fatalf("空响应事件序列不符\n得到：%v\n期望：%v", names, want)
	}
}

func TestAnthropicStreamChunkSplitAcrossFrames(t *testing.T) {
	// 帧边界落在 chunk 中间时也必须正确解析（真实上游常见）
	c := NewAnthropicStreamConverter("m")
	full := chatChunk(map[string]any{
		"choices": []any{map[string]any{
			"index": 0, "delta": map[string]any{"content": "AB"},
			"finish_reason": "stop",
		}},
	})
	var sb strings.Builder
	for i := 0; i < len(full); i += 7 {
		end := i + 7
		if end > len(full) {
			end = len(full)
		}
		sb.WriteString(c.Feed(full[i:end]))
	}
	sb.WriteString(c.Finish())

	evs := sseEvents(t, sb.String())
	var text string
	for _, e := range evs {
		if e.Event == "content_block_delta" {
			d, _ := e.Data["delta"].(map[string]any)
			text += d["text"].(string)
		}
	}
	if text != "AB" {
		t.Fatalf("跨 chunk 切分后文本应为 AB，得到 %q", text)
	}
}

func TestResponsesStreamEventSequence(t *testing.T) {
	c := NewResponsesStreamConverter()
	var sb strings.Builder
	sb.WriteString(c.Feed(chatChunk(map[string]any{
		"choices": []any{map[string]any{
			"index": 0, "delta": map[string]any{"content": "你好"},
		}},
	})))
	sb.WriteString(c.Feed(chatChunk(map[string]any{
		"choices": []any{map[string]any{
			"index": 0, "delta": map[string]any{"content": "世界"},
			"finish_reason": "stop",
		}},
	})))
	sb.WriteString(c.Feed("data: [DONE]\n\n"))
	sb.WriteString(c.Finish())

	evs := sseEvents(t, sb.String())
	names := eventNames(evs)
	want := []string{
		"response.created",
		"response.output_item.added",
		"response.content_part.added",
		"response.output_text.delta",
		"response.output_text.delta",
		"response.output_text.done",
		"response.content_part.done",
		"response.output_item.done",
		"response.completed",
		"response.done",
	}
	if strings.Join(names, ",") != strings.Join(want, ",") {
		t.Fatalf("事件序列不符\n得到：%v\n期望：%v", names, want)
	}

	// done 事件里的 text 必须是全文，不是最后一个增量
	for _, e := range evs {
		if e.Event == "response.output_text.done" {
			if e.Data["text"] != "你好世界" {
				t.Fatalf("output_text.done.text 应为全文「你好世界」，得到 %v", e.Data["text"])
			}
		}
	}

	// completed 里的 response.output 必须含完整 message 项
	for _, e := range evs {
		if e.Event == "response.completed" {
			resp, _ := e.Data["response"].(map[string]any)
			output, _ := resp["output"].([]any)
			if len(output) != 1 {
				t.Fatalf("completed.output 应有 1 项，得到 %d", len(output))
			}
			item, _ := output[0].(map[string]any)
			if item["type"] != "message" {
				t.Fatalf("output[0].type 应为 message，得到 %v", item["type"])
			}
			content, _ := item["content"].([]any)
			part, _ := content[0].(map[string]any)
			if part["text"] != "你好世界" {
				t.Fatalf("output 内容应为全文，得到 %v", part["text"])
			}
		}
	}

	// 最后一帧必须是 [DONE]
	if !strings.HasSuffix(strings.TrimSpace(sb.String()), "data: [DONE]") {
		t.Fatalf("流末尾应有 data: [DONE]")
	}
}

func TestResponsesStreamReasoning(t *testing.T) {
	c := NewResponsesStreamConverter()
	var sb strings.Builder
	sb.WriteString(c.Feed(chatChunk(map[string]any{
		"choices": []any{map[string]any{
			"index": 0, "delta": map[string]any{"reasoning_content": "推理"},
		}},
	})))
	sb.WriteString(c.Feed(chatChunk(map[string]any{
		"choices": []any{map[string]any{
			"index": 0, "delta": map[string]any{"content": "答"},
			"finish_reason": "stop",
		}},
	})))
	sb.WriteString(c.Finish())

	evs := sseEvents(t, sb.String())
	var hasReasonItem, hasReasonDelta bool
	for _, e := range evs {
		if e.Event == "response.output_item.added" {
			item, _ := e.Data["item"].(map[string]any)
			if item["type"] == "reasoning" {
				hasReasonItem = true
			}
		}
		if e.Event == "response.reasoning_summary_text.delta" {
			hasReasonDelta = true
		}
	}
	if !hasReasonItem || !hasReasonDelta {
		t.Fatalf("应产出 reasoning 项与 reasoning delta（item=%v delta=%v）", hasReasonItem, hasReasonDelta)
	}

	// completed 的 output 应有 2 项：reasoning + message
	for _, e := range evs {
		if e.Event == "response.completed" {
			resp, _ := e.Data["response"].(map[string]any)
			output, _ := resp["output"].([]any)
			if len(output) != 2 {
				t.Fatalf("有思考内容时 completed.output 应有 2 项，得到 %d", len(output))
			}
		}
	}
}

func TestScanChatFramesAndFinalChunk(t *testing.T) {
	var meta streamMeta
	chunk := chatChunk(map[string]any{
		"id": "chatcmpl-abc", "created": 1700000000, "model": "m1",
		"choices": []any{map[string]any{"index": 0, "delta": map[string]any{"content": "x"}}},
	})
	res := scanChatFrames(chunk, &meta)
	if res.FrSeen {
		t.Fatalf("这一帧没有 finish_reason，不该判定 frSeen")
	}
	if meta.ID != "chatcmpl-abc" || meta.Model != "m1" || meta.Created != 1700000000 {
		t.Fatalf("元信息采集不符：%+v", meta)
	}

	// 末帧必须复用元信息，且 finish_reason=stop
	final := ChatFinalChunk(&meta, &Usage{Prompt: 10, Completion: 5, Total: 15})
	if !strings.Contains(final, `"finish_reason":"stop"`) {
		t.Fatalf("末帧应含 finish_reason=stop：%s", final)
	}
	if !strings.Contains(final, "chatcmpl-abc") {
		t.Fatalf("末帧应复用原 id：%s", final)
	}
	if !strings.Contains(final, `"total_tokens":15`) {
		t.Fatalf("末帧应带 usage：%s", final)
	}
}

func TestScanChatFramesDoneSeen(t *testing.T) {
	var meta streamMeta
	res := scanChatFrames("data: [DONE]\n", &meta)
	if !res.DoneSeen {
		t.Fatalf("应识别出 [DONE] 帧")
	}
}

func TestAnthropicStopReasonMapping(t *testing.T) {
	cases := map[string]string{
		"tool_calls":    "tool_use",
		"function_call": "tool_use",
		"length":        "max_tokens",
		"stop":          "end_turn",
		"":              "end_turn",
		"unknown_thing": "end_turn",
	}
	for in, want := range cases {
		if got := AnthropicStopReason(in); got != want {
			t.Errorf("AnthropicStopReason(%q) = %q，期望 %q", in, got, want)
		}
	}
}
