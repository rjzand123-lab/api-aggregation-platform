package adapters

import (
	"testing"

	"aiapigo/internal/proto"
)

func TestParseAnthropicMessages(t *testing.T) {
	body := decodeJSON(t, `{
		"model":"claude-3","max_tokens":100,"stream":true,"temperature":0.3,"top_p":0.8,
		"stop_sequences":["STOP"],"system":[{"type":"text","text":"be nice"}],
		"tools":[{"name":"get_time","description":"now","input_schema":{"type":"object"}}],
		"tool_choice":{"type":"auto"},
		"messages":[
			{"role":"user","content":[{"type":"text","text":"hi"},{"type":"image","source":{"type":"base64","media_type":"image/png","data":"AAA"}}]},
			{"role":"assistant","content":[{"type":"tool_use","id":"toolu_1","name":"get_time","input":{"x":1}}]},
			{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_1","content":[{"type":"text","text":"12:00"}],"is_error":false}]}
		]
	}`)
	req, err := NewAnthropicAdapter().Parse(body)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if req.Protocol != "anthropic-messages" || req.Model != "claude-3" || !req.Stream {
		t.Fatalf("meta = %q %q %v", req.Protocol, req.Model, req.Stream)
	}
	if len(req.System) != 1 || req.System[0].Text != "be nice" {
		t.Fatalf("system = %+v", req.System)
	}
	if req.MaxTokens == nil || *req.MaxTokens != 100 || req.Stop[0] != "STOP" {
		t.Fatalf("limits = %v %v", req.MaxTokens, req.Stop)
	}
	if len(req.Messages) != 3 {
		t.Fatalf("messages = %+v", req.Messages)
	}
	if img := req.Messages[0].Parts[1]; img.Type != proto.PartImage || img.Media == nil || img.Media.Data != "AAA" || img.Media.MIME != "image/png" {
		t.Fatalf("image = %+v", img)
	}
	call := req.Messages[1].Parts[0].ToolCall
	if call == nil || call.ID != "toolu_1" || call.Name != "get_time" || string(call.Arguments) != `{"x":1}` {
		t.Fatalf("tool_use = %+v", call)
	}
	res := req.Messages[2].Parts[0].ToolRes
	if res == nil || res.CallID != "toolu_1" || len(res.Content) != 1 || res.Content[0].Text != "12:00" {
		t.Fatalf("tool_result = %+v", res)
	}
	if len(req.Tools) != 1 || req.Tools[0].Name != "get_time" || req.ToolChoice == nil || req.ToolChoice.Mode != "auto" {
		t.Fatalf("tools = %+v choice=%+v", req.Tools, req.ToolChoice)
	}
}

func TestParseAnthropicSystemString(t *testing.T) {
	req, err := NewAnthropicAdapter().Parse(decodeJSON(t, `{"model":"c","system":"sys","messages":[{"role":"user","content":"hi"}]}`))
	if err != nil {
		t.Fatal(err)
	}
	if len(req.System) != 1 || req.System[0].Text != "sys" {
		t.Fatalf("system = %+v", req.System)
	}
}

func TestParseAnthropicEmptyRejected(t *testing.T) {
	if _, err := NewAnthropicAdapter().Parse(decodeJSON(t, `{"model":"c","messages":[]}`)); err == nil {
		t.Fatal("expected validation error for empty messages")
	}
}

func TestEncodeAnthropicResponse(t *testing.T) {
	resp := &proto.Response{ID: "msg_1", Model: "claude-3", StopReason: proto.StopReasonToolCall,
		Usage: proto.Usage{InputTokens: 9, OutputTokens: 3, CacheReadTokens: 2, Raw: map[string]any{"service_tier": "standard"}},
		Choices: []proto.Choice{{Message: proto.Message{Parts: []proto.ContentPart{
			{Type: proto.PartText, Text: "ok"},
			{Type: proto.PartToolCall, ToolCall: &proto.ToolCall{ID: "toolu_1", Name: "f", Arguments: []byte(`{"a":1}`)}}}}}}}
	out, err := NewAnthropicAdapter().Encode(resp, nil)
	if err != nil {
		t.Fatal(err)
	}
	if out["type"] != "message" || out["stop_reason"] != "tool_use" {
		t.Fatalf("shape = %+v", out)
	}
	blocks := out["content"].([]any)
	if len(blocks) != 2 || blocks[1].(map[string]any)["input"].(map[string]any)["a"] != float64(1) {
		t.Fatalf("content = %+v", blocks)
	}
	usage := out["usage"].(map[string]any)
	if usage["input_tokens"] != 9 || usage["output_tokens"] != 3 || usage["cache_read_input_tokens"] != 2 || usage["service_tier"] != "standard" {
		t.Fatalf("usage = %+v", usage)
	}
}

func TestAnthropic413Shape(t *testing.T) {
	st, body := NewAnthropicAdapter().EncodeError(&proto.Error{Kind: proto.KindInvalidRequest, Code: "request_too_large", Message: "too large", HTTPStatus: 413})
	if st != 413 {
		t.Fatalf("status = %d", st)
	}
	if body["type"] != "error" {
		t.Fatalf("shape = %+v", body)
	}
	if _, ok := body["error"].(map[string]any)["message"]; !ok {
		t.Fatalf("error = %+v", body["error"])
	}
}

func TestAnthropicStream(t *testing.T) {
	evs := collectStream(t, NewAnthropicAdapter(),
		proto.StreamFrame{Type: proto.FrameStart},
		proto.StreamFrame{Type: proto.FrameDelta, Text: "hi"},
		proto.StreamFrame{Type: proto.FrameUsage, Usage: &proto.Usage{InputTokens: 2, OutputTokens: 1}},
		proto.StreamFrame{Type: proto.FrameStop, StopReason: proto.StopReasonStop},
	)
	if evs[0].Event != "message_start" {
		t.Fatalf("first = %+v", evs[0])
	}
	var names []string
	for _, e := range evs {
		names = append(names, e.Event)
	}
	want := []string{"message_start", "content_block_start", "content_block_delta", "content_block_stop", "message_delta", "message_stop"}
	if len(names) != len(want) {
		t.Fatalf("events = %v", names)
	}
	for i := range want {
		if names[i] != want[i] {
			t.Fatalf("events = %v, want %v", names, want)
		}
	}
}
