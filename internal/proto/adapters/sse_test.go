package adapters

import (
	"encoding/json"
	"strings"
	"testing"

	"aiapigo/internal/proto"
)

type flushRec struct {
	flushes int
	log     []string
}

func (f *flushRec) Flush() { f.flushes++ }

func decodeJSON(t *testing.T, s string) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal([]byte(s), &m); err != nil {
		t.Fatalf("bad json %q: %v", s, err)
	}
	return m
}

func TestSSEParseMultiLineData(t *testing.T) {
	raw := ": ping comment\n\nevent: message_start\ndata: {\"a\":1}\n\n" +
		"data: line1\ndata: line2\n\nevent: done\ndata: [DONE]\r\n\r\n"
	evs := ParseSSE([]byte(raw))
	if len(evs) != 3 {
		t.Fatalf("want 3 events, got %d: %+v", len(evs), evs)
	}
	if evs[0].Event != "message_start" || evs[0].Data != `{"a":1}` {
		t.Errorf("event0 = %+v", evs[0])
	}
	if evs[1].Data != "line1\nline2" || evs[1].Event != "" {
		t.Errorf("event1 = %+v", evs[1])
	}
	if !evs[2].Done || evs[2].Data != "[DONE]" {
		t.Errorf("event2 should be done, got %+v", evs[2])
	}
}

func TestSSEIncrementalFeed(t *testing.T) {
	var d SSEDecoder
	var got []SSEEvent
	for _, chunk := range []string{"data: he", "llo\n", "\ndata: wor", "ld\n\n"} {
		got = append(got, d.Feed([]byte(chunk))...)
	}
	if len(got) != 2 || got[0].Data != "hello" || got[1].Data != "world" {
		t.Fatalf("incremental parse = %+v", got)
	}
	// 无结尾空行的残留 data 在 Flush 时取出
	d2 := SSEDecoder{}
	if evs := d2.Feed([]byte("data: tail\n")); len(evs) != 0 {
		t.Fatalf("unexpected earlier event: %+v", evs)
	}
	if evs := d2.Flush(); len(evs) != 1 || evs[0].Data != "tail" {
		t.Fatalf("flush = %+v", evs)
	}
}

func TestSSEWriteFlush(t *testing.T) {
	var buf strings.Builder
	fr := &flushRec{}
	if err := WriteSSE(&buf, fr, "response.output_text.delta", `{"delta":"hi"}`); err != nil {
		t.Fatal(err)
	}
	want := "event: response.output_text.delta\ndata: {\"delta\":\"hi\"}\n\n"
	if buf.String() != want {
		t.Fatalf("write = %q, want %q", buf.String(), want)
	}
	if fr.flushes != 1 {
		t.Fatalf("flushes = %d, want 1", fr.flushes)
	}
	// flusher nil 时不 panic
	buf.Reset()
	if err := WriteSSE(&buf, nil, "", "[DONE]"); err != nil || buf.String() != "data: [DONE]\n\n" {
		t.Fatalf("nil flusher write = %q err=%v", buf.String(), err)
	}
}

func collectStream(t *testing.T, a proto.InboundAdapter, frames ...proto.StreamFrame) []SSEEvent {
	t.Helper()
	ch := make(chan proto.StreamFrame, len(frames))
	for _, f := range frames {
		ch <- f
	}
	close(ch)
	var buf strings.Builder
	fr := &flushRec{}
	if err := a.EncodeStream(&buf, fr, ch); err != nil {
		t.Fatal(err)
	}
	if fr.flushes != len(ParseSSE([]byte(buf.String()))) {
		t.Errorf("flushes=%d events=%d（每帧写出后应立即 flush）", fr.flushes, len(ParseSSE([]byte(buf.String()))))
	}
	return ParseSSE([]byte(buf.String()))
}

func TestParseChatRequest(t *testing.T) {
	// Assistant tool_calls 与后续 tool 消息成对（Validate 要求 tool_call 有对应结果）
	body := decodeJSON(t, `{
		"model":"gpt-4o","stream":true,"max_tokens":128,"temperature":0.5,"top_p":0.9,
		"stop":["END"],"user":"u1","custom_flag":true,
		"messages":[
			{"role":"system","content":"You are helpful"},
			{"role":"assistant","tool_calls":[{"id":"call_1","type":"function","function":{"name":"get_weather","arguments":"{\"city\":\"bj\"}"}}]},
			{"role":"tool","tool_call_id":"call_1","content":"sunny"},
			{"role":"user","content":"hi"}
		],
		"tools":[{"type":"function","function":{"name":"get_weather","description":"weather","parameters":{"type":"object"}}}],
		"tool_choice":"auto"
	}`)
	req, err := NewOpenAIChatAdapter().Parse(body)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if req.Protocol != "openai-chat" || req.Model != "gpt-4o" || !req.Stream {
		t.Errorf("meta = %q %q %v", req.Protocol, req.Model, req.Stream)
	}
	if req.MaxTokens == nil || *req.MaxTokens != 128 || req.Temperature == nil || *req.Temperature != 0.5 {
		t.Errorf("params = %+v %+v", req.MaxTokens, req.Temperature)
	}
	if req.TopP == nil || *req.TopP != 0.9 || len(req.Stop) != 1 || req.Stop[0] != "END" {
		t.Errorf("top_p/stop = %v %v", req.TopP, req.Stop)
	}
	if req.Metadata["user"] != "u1" {
		t.Errorf("metadata = %+v", req.Metadata)
	}
	if req.Messages[0].Role != proto.RoleSystem || req.Messages[0].Parts[0].Text != "You are helpful" {
		t.Errorf("system message = %+v", req.Messages[0])
	}
	if len(req.Messages) != 4 {
		t.Fatalf("messages len = %d: %+v", len(req.Messages), req.Messages)
	}
	if req.Messages[1].Role != proto.RoleAssistant || string(req.Messages[1].Parts[0].ToolCall.Arguments) != `{"city":"bj"}` {
		t.Errorf("assistant tool call = %+v", req.Messages[1])
	}
	if req.Messages[2].Parts[0].Type != proto.PartText || req.Messages[2].Role != proto.RoleTool {
		t.Errorf("tool message = %+v", req.Messages[2])
	}
	if len(req.Tools) != 1 || req.Tools[0].Name != "get_weather" || len(req.Tools[0].Schema) == 0 {
		t.Errorf("tools = %+v", req.Tools)
	}
	if req.ToolChoice == nil || req.ToolChoice.Mode != "auto" {
		t.Errorf("tool_choice = %+v", req.ToolChoice)
	}
	if _, ok := req.Unknown["custom_flag"]; !ok {
		t.Errorf("unknown lost: %+v", req.Unknown)
	}
	if req.Raw["model"] != "gpt-4o" {
		t.Errorf("raw lost: %+v", req.Raw)
	}
}

func TestEncodeChatResponse(t *testing.T) {
	resp := &proto.Response{ID: "chatcmpl-1", Model: "gpt-4o", Usage: proto.Usage{InputTokens: 5, OutputTokens: 7},
		StopReason: proto.StopReasonStop, Choices: []proto.Choice{{Index: 0,
			Message: proto.Message{Role: proto.RoleAssistant, Parts: []proto.ContentPart{{Type: proto.PartText, Text: "hello"}}}}}}
	out, err := NewOpenAIChatAdapter().Encode(resp, nil)
	if err != nil {
		t.Fatal(err)
	}
	ch := out["choices"].([]any)[0].(map[string]any)
	if out["object"] != "chat.completion" || ch["finish_reason"] != "stop" {
		t.Fatalf("shape = %+v", out)
	}
	msg := ch["message"].(map[string]any)
	if msg["role"] != "assistant" || msg["content"] != "hello" {
		t.Fatalf("message = %+v", msg)
	}
	usage := out["usage"].(map[string]any)
	if usage["prompt_tokens"] != 5 || usage["completion_tokens"] != 7 || usage["total_tokens"] != 12 {
		t.Fatalf("usage = %+v", usage)
	}
	// raw data passthrough
	raw, _ := NewOpenAIChatAdapter().Encode(resp, map[string]any{"data": "x"})
	if raw["data"] != "x" {
		t.Fatalf("raw passthrough = %+v", raw)
	}
}

func TestChatJSONMode(t *testing.T) {
	body := decodeJSON(t, `{"model":"gpt-4o","messages":[{"role":"user","content":"q"}],
		"response_format":{"type":"json_object"}}`)
	req, err := NewOpenAIChatAdapter().Parse(body)
	if err != nil {
		t.Fatal(err)
	}
	if req.ResponseFmt == nil || req.ResponseFmt.Type != "json_object" {
		t.Fatalf("response_format = %+v", req.ResponseFmt)
	}
	body2 := decodeJSON(t, `{"model":"gpt-4o","messages":[{"role":"user","content":"q"}],
		"response_format":{"type":"json_schema","json_schema":{"name":"s","schema":{"type":"object"},"strict":true}}}`)
	req2, err := NewOpenAIChatAdapter().Parse(body2)
	if err != nil {
		t.Fatal(err)
	}
	if req2.ResponseFmt == nil || req2.ResponseFmt.Type != "json_schema" || req2.ResponseFmt.Name != "s" || !req2.ResponseFmt.Strict {
		t.Fatalf("json_schema = %+v", req2.ResponseFmt)
	}
}

func TestChatMultiModal(t *testing.T) {
	body := decodeJSON(t, `{"model":"gpt-4o","messages":[{"role":"user","content":[
		{"type":"text","text":"看图"},
		{"type":"image_url","image_url":{"url":"https://x/a.png"}},
		{"type":"image_url","image_url":{"url":"data:image/png;base64,iVBORw0"}},
		{"type":"input_audio","input_audio":{"data":"AAAA","format":"wav"}}
	]}]}`)
	req, err := NewOpenAIChatAdapter().Parse(body)
	if err != nil {
		t.Fatal(err)
	}
	parts := req.Messages[0].Parts
	if len(parts) != 4 || parts[0].Type != proto.PartText || parts[0].Text != "看图" {
		t.Fatalf("parts = %+v", parts)
	}
	if parts[1].Media == nil || parts[1].Media.URL != "https://x/a.png" {
		t.Errorf("image url media = %+v", parts[1].Media)
	}
	if parts[2].Media == nil || parts[2].Media.Data != "iVBORw0" || parts[2].Media.MIME != "image/png" {
		t.Errorf("data url media = %+v", parts[2].Media)
	}
	if parts[3].Type != proto.PartAudio || parts[3].Media == nil || parts[3].Media.Data != "AAAA" {
		t.Errorf("audio = %+v", parts[3])
	}
}

func TestChatStreamToolCall(t *testing.T) {
	a := NewOpenAIChatAdapter()
	evs := collectStream(t, a,
		proto.StreamFrame{Type: proto.FrameStart},
		proto.StreamFrame{Type: proto.FrameDelta, Text: "hi"},
		proto.StreamFrame{Type: proto.FrameToolCallDelta, ToolCallID: "call_1", ToolName: "get_weather", ArgsDelta: `{"city":"bj"}`},
		proto.StreamFrame{Type: proto.FrameStop, StopReason: proto.StopReasonToolCall},
	)
	if evs[len(evs)-1].Data != "[DONE]" {
		t.Fatalf("last = %+v", evs[len(evs)-1])
	}
	var first = decodeJSON(t, evs[0].Data)
	ch := first["choices"].([]any)[0].(map[string]any)
	if ch["delta"].(map[string]any)["role"] != "assistant" {
		t.Fatalf("first delta = %+v", ch)
	}
	var sawTool, sawFinish bool
	for _, e := range evs[:len(evs)-1] {
		m := decodeJSON(t, e.Data)
		chs := m["choices"].([]any)
		if len(chs) == 0 {
			continue
		}
		ch := chs[0].(map[string]any)
		if fr, ok := ch["finish_reason"].(string); ok && fr == "tool_calls" {
			sawFinish = true
		}
		delta := ch["delta"].(map[string]any)
		if tcs, ok := delta["tool_calls"].([]any); ok {
			fn := tcs[0].(map[string]any)["function"].(map[string]any)
			if fn["name"] == "get_weather" && fn["arguments"] == `{"city":"bj"}` {
				sawTool = true
			}
		}
	}
	if !sawTool || !sawFinish {
		t.Fatalf("sawTool=%v sawFinish=%v events=%+v", sawTool, sawFinish, evs)
	}
}

func TestChatEncodeError(t *testing.T) {
	st, body := NewOpenAIChatAdapter().EncodeError(&proto.Error{Kind: proto.KindInvalidRequest, Code: "x", Message: "bad", HTTPStatus: 413})
	if st != 413 {
		t.Fatalf("status = %d", st)
	}
	if body["error"].(map[string]any)["message"] != "bad" {
		t.Fatalf("body = %+v", body)
	}
}
