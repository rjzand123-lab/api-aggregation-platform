// 流式管道端到端测试：模拟上游 SSE，验证 PipeStreamProto 输出给客户端的字节流
//
// 为什么不用真实上游：真实请求会写 request_logs 并扣费，污染生产数据。
// 这里用 httptest 构造上游响应体，走完整的 PipeStreamProto 路径，
// 断言最终写进 ResponseRecorder 的字节流符合客户端协议。
package app

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// fakeFlusher httptest.ResponseRecorder 不实现 http.Flusher，这里补一个
type fakeFlusher struct{ *httptest.ResponseRecorder }

func (f fakeFlusher) Flush() {}

// upstreamSSE 构造一个可读的上游响应体
func upstreamSSE(frames ...string) io.ReadCloser {
	return io.NopCloser(strings.NewReader(strings.Join(frames, "")))
}

func TestPipeStreamProtoChatClientPassthrough(t *testing.T) {
	// chat 客户端：帧原样转发，不改写内容
	frames := []string{
		chatChunk(map[string]any{
			"id": "chatcmpl-1", "object": "chat.completion.chunk",
			"choices": []any{map[string]any{"index": 0, "delta": map[string]any{"content": "hi"}}},
		}),
		chatChunk(map[string]any{
			"id": "chatcmpl-1",
			"choices": []any{map[string]any{"index": 0, "delta": map[string]any{}, "finish_reason": "stop"}},
		}),
		"data: [DONE]\n\n",
	}
	rec := httptest.NewRecorder()
	out := PipeStreamProto(rec, fakeFlusher{rec}, upstreamSSE(frames...), false, false, "", "m1")

	if !out.WroteAny {
		t.Fatalf("应写出内容")
	}
	if out.FinishRsn != "stop" {
		t.Fatalf("FinishRsn 应为 stop，得到 %q", out.FinishRsn)
	}
	body := rec.Body.String()
	if !strings.Contains(body, `"content":"hi"`) {
		t.Fatalf("chat 客户端应收到原始内容：%s", body)
	}
	// chat 客户端不应看到 anthropic/responses 事件
	if strings.Contains(body, "content_block_delta") || strings.Contains(body, "response.created") {
		t.Fatalf("chat 客户端不该收到协议转换事件：%s", body)
	}
}

func TestPipeStreamProtoAnthropicClient(t *testing.T) {
	frames := []string{
		chatChunk(map[string]any{
			"id": "chatcmpl-1", "model": "m1",
			"choices": []any{map[string]any{"index": 0, "delta": map[string]any{"content": "你好"}}},
		}),
		chatChunk(map[string]any{
			"choices": []any{map[string]any{"index": 0, "delta": map[string]any{"content": "世界"},
				"finish_reason": "stop"}},
		}),
		"data: [DONE]\n\n",
	}
	rec := httptest.NewRecorder()
	out := PipeStreamProto(rec, fakeFlusher{rec}, upstreamSSE(frames...), false, true, "", "m1")

	body := rec.Body.String()

	// 必须出现 Anthropic 事件
	for _, want := range []string{"message_start", "content_block_delta", "message_delta", "message_stop"} {
		if !strings.Contains(body, "event: "+want) {
			t.Fatalf("Anthropic 客户端应收到 event: %s\n实际：%s", want, body)
		}
	}
	// 不该出现 chat 帧或 responses 事件
	if strings.Contains(body, "chat.completion.chunk") {
		t.Fatalf("Anthropic 客户端不该收到 chat 帧：%s", body)
	}
	if strings.Contains(body, "response.created") {
		t.Fatalf("Anthropic 客户端不该收到 responses 事件：%s", body)
	}
	// 文本增量拼接
	if !strings.Contains(body, "你好") || !strings.Contains(body, "世界") {
		t.Fatalf("应包含文本增量：%s", body)
	}
	// 用量与结束原因要能被上层取到（写日志与扣费依赖）
	if out.FinishRsn != "stop" {
		t.Fatalf("FinishRsn 应为 stop，得到 %q", out.FinishRsn)
	}
}

func TestPipeStreamProtoResponsesClient(t *testing.T) {
	frames := []string{
		chatChunk(map[string]any{
			"choices": []any{map[string]any{"index": 0, "delta": map[string]any{"content": "答案"}}},
		}),
		chatChunk(map[string]any{
			"choices": []any{map[string]any{"index": 0, "delta": map[string]any{}, "finish_reason": "stop"}},
		}),
		"data: [DONE]\n\n",
	}
	rec := httptest.NewRecorder()
	PipeStreamProto(rec, fakeFlusher{rec}, upstreamSSE(frames...), true, false, "", "m1")

	body := rec.Body.String()
	for _, want := range []string{"response.created", "response.output_text.delta", "response.completed"} {
		if !strings.Contains(body, "event: "+want) {
			t.Fatalf("Responses 客户端应收到 event: %s\n实际：%s", want, body)
		}
	}
	if strings.Contains(body, "chat.completion.chunk") {
		t.Fatalf("Responses 客户端不该收到 chat 帧：%s", body)
	}
	if strings.Contains(body, "content_block_delta") {
		t.Fatalf("Responses 客户端不该收到 Anthropic 事件：%s", body)
	}
}

func TestPipeStreamProtoChatFinalChunkFallback(t *testing.T) {
	// 上游只发 [DONE] 不发 finish_reason：chat 客户端必须收到补的末帧
	frames := []string{
		chatChunk(map[string]any{
			"id": "chatcmpl-9", "model": "m1",
			"choices": []any{map[string]any{"index": 0, "delta": map[string]any{"content": "x"}}},
		}),
		"data: [DONE]\n\n",
	}
	rec := httptest.NewRecorder()
	PipeStreamProto(rec, fakeFlusher{rec}, upstreamSSE(frames...), false, false, "", "m1")

	body := rec.Body.String()
	if !strings.Contains(body, `"finish_reason":"stop"`) {
		t.Fatalf("chat 客户端应收到补的末帧（含 finish_reason=stop）：%s", body)
	}
	if !strings.Contains(body, "chatcmpl-9") {
		t.Fatalf("补的末帧应复用上游 id：%s", body)
	}
}

func TestPipeStreamProtoAnthropicEmptyUpstream(t *testing.T) {
	// 上游直接断流：Anthropic 客户端仍须收到完整收尾序列
	rec := httptest.NewRecorder()
	PipeStreamProto(rec, fakeFlusher{rec}, upstreamSSE(), false, true, "", "m1")

	body := rec.Body.String()
	if !strings.Contains(body, "message_start") || !strings.Contains(body, "message_stop") {
		t.Fatalf("空上游也须给出完整 Anthropic 事件序列：%s", body)
	}
}

func TestPipeStreamProtoSetsSSEHeaders(t *testing.T) {
	rec := httptest.NewRecorder()
	PipeStreamProto(rec, fakeFlusher{rec}, upstreamSSE(), false, false, "", "m1")
	if ct := rec.Header().Get("Content-Type"); ct != "text/event-stream" {
		t.Fatalf("Content-Type 应为 text/event-stream，得到 %q", ct)
	}
	if rec.Header().Get("X-Accel-Buffering") != "no" {
		t.Fatalf("必须设置 X-Accel-Buffering: no，否则 nginx 会缓冲整个流")
	}
}

var _ = http.StatusOK
