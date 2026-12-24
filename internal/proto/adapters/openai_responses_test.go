package adapters

import (
	"testing"

	"aiapigo/internal/proto"
)

func TestParseResponsesRequest(t *testing.T) {
	body := decodeJSON(t, `{
		"model":"gpt-4o","input":"hello","instructions":"be brief",
		"max_output_tokens":64,"temperature":0.2,"stream":true,
		"tools":[{"type":"function","name":"get_time","description":"now","parameters":{"type":"object"}}],
		"metadata":{"k":"v"},"store":false
	}`)
	req, err := NewOpenAIResponsesAdapter().Parse(body)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if req.Protocol != "openai-responses" || req.Model != "gpt-4o" || !req.Stream {
		t.Fatalf("meta = %q %q %v", req.Protocol, req.Model, req.Stream)
	}
	if len(req.System) != 1 || req.System[0].Text != "be brief" {
		t.Fatalf("system = %+v", req.System)
	}
	if len(req.Messages) != 1 || req.Messages[0].Role != proto.RoleUser || req.Messages[0].Parts[0].Text != "hello" {
		t.Fatalf("messages = %+v", req.Messages)
	}
	if req.MaxTokens == nil || *req.MaxTokens != 64 {
		t.Fatalf("max tokens = %v", req.MaxTokens)
	}
	if len(req.Tools) != 1 || req.Tools[0].Name != "get_time" {
		t.Fatalf("tools = %+v", req.Tools)
	}
	if len(req.Unknown) != 0 {
		t.Fatalf("unknown = %+v", req.Unknown)
	}
}

func TestResponsesToolItems(t *testing.T) {
	body := decodeJSON(t, `{
		"model":"gpt-4o",
		"input":[
			{"role":"user","content":[{"type":"input_text","text":"天气?"},{"type":"input_image","image_url":"https://x/a.png"}]},
			{"type":"function_call","call_id":"call_1","name":"get_weather","arguments":"{\"city\":\"bj\"}"},
			{"type":"function_call_output","call_id":"call_1","output":"sunny"}
		],
		"tools":[{"type":"function","name":"get_weather","parameters":{"type":"object"}},{"type":"web_search"}]
	}`)
	req, err := NewOpenAIResponsesAdapter().Parse(body)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if len(req.Messages) != 3 {
		t.Fatalf("messages = %d: %+v", len(req.Messages), req.Messages)
	}
	if req.Messages[0].Parts[1].Media == nil || req.Messages[0].Parts[1].Media.URL != "https://x/a.png" {
		t.Errorf("image = %+v", req.Messages[0].Parts[1])
	}
	call := req.Messages[1].Parts[0].ToolCall
	if req.Messages[1].Role != proto.RoleAssistant || call == nil || call.ID != "call_1" || string(call.Arguments) != `{"city":"bj"}` {
		t.Errorf("function_call = %+v", req.Messages[1])
	}
	if req.Messages[2].Role != proto.RoleTool || req.Messages[2].Parts[0].ToolRes.CallID != "call_1" {
		t.Errorf("tool output = %+v", req.Messages[2])
	}
	if len(req.Tools) != 1 {
		t.Errorf("tools = %+v", req.Tools)
	}
}

func TestEncodeResponsesResponse(t *testing.T) {
	resp := &proto.Response{ID: "resp-1", Model: "gpt-4o", Usage: proto.Usage{InputTokens: 3, OutputTokens: 4},
		Choices: []proto.Choice{{Message: proto.Message{Parts: []proto.ContentPart{
			{Type: proto.PartText, Text: "ok"},
			{Type: proto.PartToolCall, ToolCall: &proto.ToolCall{ID: "call_1", Name: "f", Arguments: []byte(`{"a":1}`)}}}}}}}
	out, err := NewOpenAIResponsesAdapter().Encode(resp, nil)
	if err != nil {
		t.Fatal(err)
	}
	if out["output_text"] != "ok" {
		t.Fatalf("output_text = %v", out["output_text"])
	}
	if len(out["output"].([]any)) != 2 {
		t.Fatalf("output = %+v", out["output"])
	}
	usage := out["usage"].(map[string]any)
	if usage["input_tokens"] != 3 || usage["output_tokens"] != 4 || usage["total_tokens"] != 7 {
		t.Fatalf("usage = %+v", usage)
	}
}

func TestResponsesStream(t *testing.T) {
	evs := collectStream(t, NewOpenAIResponsesAdapter(),
		proto.StreamFrame{Type: proto.FrameStart},
		proto.StreamFrame{Type: proto.FrameDelta, Text: "hi"},
		proto.StreamFrame{Type: proto.FrameStop, StopReason: proto.StopReasonStop},
	)
	if evs[0].Event != "response.created" || evs[1].Event != "response.output_text.delta" {
		t.Fatalf("events = %+v", evs)
	}
	if evs[len(evs)-1].Event != "response.completed" {
		t.Fatalf("last = %+v", evs[len(evs)-1])
	}
}

func TestResponsesEncodeError(t *testing.T) {
	st, body := NewOpenAIResponsesAdapter().EncodeError(&proto.Error{Kind: proto.KindRateLimit, Code: "rl", Message: "slow"})
	if st != 429 {
		t.Fatalf("status = %d", st)
	}
	if body["error"].(map[string]any)["code"] != "rl" {
		t.Fatalf("body = %+v", body)
	}
}
