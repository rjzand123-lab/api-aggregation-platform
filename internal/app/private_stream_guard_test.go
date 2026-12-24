// 私有流 guard、客户端协议转换与 Anthropic 上游响应侧回归测试。
package app

import (
	"encoding/json"
	"io"
	"net/http/httptest"
	"strings"
	"testing"
)

func runPrivate(t *testing.T, proto string, body string, isResp, isAnth bool, guard *StreamGuard) (string, StreamOutcome) {
	t.Helper()
	w := httptest.NewRecorder()
	out := PipeStreamRep(w, w, io.NopCloser(strings.NewReader(body)), isResp, isAnth, proto, "m", nil, guard)
	return w.Body.String(), out
}

func qoderBody(parts ...string) string {
	var b strings.Builder
	for _, p := range parts {
		b.WriteString("data: {\"statusCodeValue\":200,\"body\":\"{\\\"choices\\\":[{\\\"delta\\\":{\\\"content\\\":\\\"" + p + "\\\"}}]}\"}\n\n")
	}
	return b.String()
}

const geminiStreamBody = "data: {\"response\":{\"candidates\":[{\"content\":{\"parts\":[{\"text\":\"hi\"}]},\"finishReason\":\"STOP\"}],\"usageMetadata\":{\"promptTokenCount\":3,\"candidatesTokenCount\":2,\"totalTokenCount\":5}}}\n\n"

const doubaoStreamBody = "id: 1\nevent: STREAM_MSG_NOTIFY\ndata: {\"content\":{\"block_type\":10000,\"content\":{\"text_block\":{\"text\":\"hi\"}}}}\n\n" +
	"id: 2\nevent: SSE_REPLY_END\ndata: {}\n\n"

// TestPrivateStreamGuardBlocks 私有流必须过透支 guard：超限收尾、停止转发。
func TestPrivateStreamGuardBlocks(t *testing.T) {
	for _, tc := range []struct {
		proto, body string
	}{
		{"qoder", qoderBody("abcde", "fghij")},
		{"gemini-cli", geminiStreamBody},
		{"doubao", doubaoStreamBody},
	} {
		g := &StreamGuard{limit: 1}
		body, out := runPrivate(t, tc.proto, tc.body, false, false, g)
		if out.FinishRsn != overdraftFinishReason || !out.WroteAny {
			t.Fatalf("%s: 应被 guard 掐断，finish=%q wrote=%v", tc.proto, out.FinishRsn, out.WroteAny)
		}
		if !strings.Contains(body, "finish_reason\":\"length") || !strings.Contains(body, "[DONE]") {
			t.Fatalf("%s: 掐断收尾应为 length+[DONE]：%s", tc.proto, body)
		}
	}
}

// TestPrivateStreamGuardNil 无 guard（余额充足）时内容原样转发并正确置位。
func TestPrivateStreamGuardNil(t *testing.T) {
	body, out := runPrivate(t, "qoder", qoderBody("hello"), false, false, nil)
	if !out.ContentSeen || !out.WroteAny || !out.HeadersSent {
		t.Fatalf("状态位应全置：sent=%v wrote=%v seen=%v", out.HeadersSent, out.WroteAny, out.ContentSeen)
	}
	if !strings.Contains(body, "hello") || strings.Contains(body, "[网关提示]") {
		t.Fatalf("无 guard 应原样输出：%s", body)
	}
}

// TestPrivateStreamClientProtocolMatrix 三条私有流在 Anthropic / Responses 客户端下的帧形状。
func TestPrivateStreamClientProtocolMatrix(t *testing.T) {
	for _, tc := range []struct{ proto, body string }{
		{"qoder", qoderBody("hi")},
		{"gemini-cli", geminiStreamBody},
		{"doubao", doubaoStreamBody},
	} {
		anth, out := runPrivate(t, tc.proto, tc.body, false, true, nil)
		if !out.WroteAny {
			t.Fatalf("%s anthropic: 未写出", tc.proto)
		}
		for _, want := range []string{"event: message_start", "content_block_delta", "text_delta", "message_stop"} {
			if !strings.Contains(anth, want) {
				t.Fatalf("%s anthropic 缺 %s：%s", tc.proto, want, anth)
			}
		}
		resp, out := runPrivate(t, tc.proto, tc.body, true, false, nil)
		if !out.WroteAny {
			t.Fatalf("%s responses: 未写出", tc.proto)
		}
		for _, want := range []string{"response.output_text.delta", "response.completed"} {
			if !strings.Contains(resp, want) {
				t.Fatalf("%s responses 缺 %s：%s", tc.proto, want, resp)
			}
		}
	}
}

// TestGeminiStreamUsageCaptured Gemini 的 usageMetadata 必须进 StreamOutcome（不静默丢）。
func TestGeminiStreamUsageCaptured(t *testing.T) {
	_, out := runPrivate(t, "gemini-cli", geminiStreamBody, false, false, nil)
	if out.Usage.Prompt != 3 || out.Usage.Completion != 2 || out.Usage.Total != 5 {
		t.Fatalf("gemini usage 采集错误：%+v", out.Usage)
	}
}

// TestAnthropicNonStreamNormalize Anthropic message → chat completion（A4 非流式）。
func TestAnthropicNonStreamNormalize(t *testing.T) {
	in := `{"id":"msg_1","type":"message","role":"assistant","model":"claude-x","content":[` +
		`{"type":"thinking","thinking":"想"},{"type":"text","text":"答"},` +
		`{"type":"tool_use","id":"toolu_1","name":"f","input":{"a":1}}],` +
		`"stop_reason":"tool_use","usage":{"input_tokens":5,"output_tokens":7,"cache_read_input_tokens":2}}`
	out := (&App{}).NormalizeNonStream([]byte(in), "anthropic", "claude-x")
	var m map[string]any
	if err := json.Unmarshal(out, &m); err != nil {
		t.Fatalf("输出不是合法 JSON：%v %s", err, out)
	}
	ch := firstChoice(m)
	msg, _ := ch["message"].(map[string]any)
	if msg["content"] != "答" || msg["reasoning_content"] != "想" || ch["finish_reason"] != "tool_calls" {
		t.Fatalf("转换错误：%s", out)
	}
	if calls, _ := msg["tool_calls"].([]any); len(calls) != 1 {
		t.Fatalf("tool_calls 缺失：%s", out)
	}
	u := ExtractUsageTokens(m["usage"])
	if u.Prompt != 5 || u.Completion != 7 || u.Cached != 2 {
		t.Fatalf("usage 映射错误：%+v", u)
	}
	if ResponseSideUnsupported("anthropic") {
		t.Fatal("anthropic 响应侧应为已支持")
	}
}

const anthropicStreamBody = "event: message_start\ndata: {\"type\":\"message_start\",\"message\":{\"id\":\"msg_9\",\"model\":\"claude-x\",\"usage\":{\"input_tokens\":5,\"output_tokens\":0,\"cache_read_input_tokens\":2}}}\n\n" +
	"event: content_block_start\ndata: {\"type\":\"content_block_start\",\"index\":0,\"content_block\":{\"type\":\"thinking\",\"thinking\":\"\"}}\n\n" +
	"event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"index\":0,\"delta\":{\"type\":\"thinking_delta\",\"thinking\":\"想\"}}\n\n" +
	"event: content_block_stop\ndata: {\"type\":\"content_block_stop\",\"index\":0}\n\n" +
	"event: content_block_start\ndata: {\"type\":\"content_block_start\",\"index\":1,\"content_block\":{\"type\":\"text\",\"text\":\"\"}}\n\n" +
	"event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"index\":1,\"delta\":{\"type\":\"text_delta\",\"text\":\"hi\"}}\n\n" +
	"event: content_block_stop\ndata: {\"type\":\"content_block_stop\",\"index\":1}\n\n" +
	"event: content_block_start\ndata: {\"type\":\"content_block_start\",\"index\":2,\"content_block\":{\"type\":\"tool_use\",\"id\":\"toolu_x\",\"name\":\"f\",\"input\":{}}}\n\n" +
	"event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"index\":2,\"delta\":{\"type\":\"input_json_delta\",\"partial_json\":\"{\\\"a\\\":1}\"}}\n\n" +
	"event: content_block_stop\ndata: {\"type\":\"content_block_stop\",\"index\":2}\n\n" +
	"event: message_delta\ndata: {\"type\":\"message_delta\",\"delta\":{\"stop_reason\":\"tool_use\"},\"usage\":{\"output_tokens\":7}}\n\n" +
	"event: message_stop\ndata: {\"type\":\"message_stop\"}\n\n"

// TestAnthropicUpstreamStream Anthropic 上游流 → 三种客户端协议，usage 入账。
func TestAnthropicUpstreamStream(t *testing.T) {
	body, out := runPrivate(t, "anthropic", anthropicStreamBody, false, false, nil)
	if !out.WroteAny || out.FinishRsn != "tool_calls" {
		t.Fatalf("收尾/结束原因错误：wrote=%v finish=%q", out.WroteAny, out.FinishRsn)
	}
	if out.Usage.Prompt != 5 || out.Usage.Completion != 7 || out.Usage.Cached != 2 {
		t.Fatalf("usage 采集错误：%+v", out.Usage)
	}
	for _, want := range []string{`"content":"hi"`, `"reasoning_content":"想"`, `"tool_calls"`, `"finish_reason":"tool_calls"`, `"usage"`, "[DONE]"} {
		if !strings.Contains(body, want) {
			t.Fatalf("chat 输出缺 %s：%s", want, body)
		}
	}

	anth, out := runPrivate(t, "anthropic", anthropicStreamBody, false, true, nil)
	if !out.WroteAny || out.FinishRsn != "tool_calls" {
		t.Fatalf("anthropic 客户端收尾错误：%+v", out)
	}
	if out.Usage.Prompt != 5 || out.Usage.Completion != 7 {
		t.Fatalf("anthropic 客户端 usage 错误：%+v", out.Usage)
	}
	for _, want := range []string{"message_start", "thinking_delta", "text_delta", "input_json_delta", "message_stop"} {
		if !strings.Contains(anth, want) {
			t.Fatalf("anthropic 输出缺 %s：%s", want, anth)
		}
	}

	resp, out := runPrivate(t, "anthropic", anthropicStreamBody, true, false, nil)
	if !out.WroteAny {
		t.Fatal("responses 客户端未写出")
	}
	for _, want := range []string{"response.output_text.delta", "response.completed"} {
		if !strings.Contains(resp, want) {
			t.Fatalf("responses 输出缺 %s：%s", want, resp)
		}
	}
}

// TestAnthropicUpstreamStreamError 上游 error 事件必须上报，不伪装成功。
func TestAnthropicUpstreamStreamError(t *testing.T) {
	b := "event: error\ndata: {\"type\":\"error\",\"error\":{\"type\":\"overloaded_error\",\"message\":\"Overloaded\"}}\n\n"
	_, out := runPrivate(t, "anthropic", b, false, false, nil)
	if out.ErrMsg != "Overloaded" {
		t.Fatalf("应上报 error 事件文案，实际 %q", out.ErrMsg)
	}
}
