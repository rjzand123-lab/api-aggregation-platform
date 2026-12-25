// 流式收尾阶段本地缓存估算注入测试（2026-12-25）。
package app

import (
	"io"
	"net/http/httptest"
	"strings"
	"testing"
)

// TestStreamCacheHintTraeUsage 流式收尾带 cacheHint 时，Trae usage 帧应含估算 cached_tokens，
// 且 out.CacheSource 标记为 gateway_estimate。
func TestStreamCacheHintTraeUsage(t *testing.T) {
	body := "event: output\ndata: {\"response\":\"hi\"}\n\n" +
		"event: token_usage\ndata: {\"prompt_tokens\":100,\"completion_tokens\":10,\"total_tokens\":110}\n\n" +
		"event: done\ndata: {\"finish_reason\":\"stop\"}\n\n"
	w := httptest.NewRecorder()
	out := PipeStreamRepWithCacheHint(w, w, io.NopCloser(strings.NewReader(body)), false, false, "trae", "m", nil, nil, 80)
	if out.CacheSource != sessionCacheSourceEstimate {
		t.Fatalf("CacheSource=%q，期望 %q", out.CacheSource, sessionCacheSourceEstimate)
	}
	if out.Usage.Cached != 0 {
		t.Fatalf("计费原始 usage 不得被估算值污染：%+v", out.Usage)
	}
	if out.DisplayUsage.Cached != 80 {
		t.Fatalf("展示用量应带估算命中 80：%+v", out.DisplayUsage)
	}
	if !strings.Contains(w.Body.String(), `"cached_tokens":80`) {
		t.Fatalf("usage 帧应带估算 cached_tokens：%s", w.Body.String())
	}
}

// TestStreamCacheHintKeepsUpstreamCached 上游已报缓存命中时不覆盖、不标估算来源。
func TestStreamCacheHintKeepsUpstreamCached(t *testing.T) {
	body := "event: token_usage\ndata: {\"prompt_tokens\":100,\"completion_tokens\":10,\"total_tokens\":110,\"cache_read_input_tokens\":40}\n\n" +
		"event: done\ndata: {\"finish_reason\":\"stop\"}\n\n"
	w := httptest.NewRecorder()
	out := PipeStreamRepWithCacheHint(w, w, io.NopCloser(strings.NewReader(body)), false, false, "trae", "m", nil, nil, 80)
	if out.CacheSource != "" {
		t.Fatalf("上游已报缓存命中不应标估算来源：%q", out.CacheSource)
	}
	if out.Usage.Cached != 40 || out.DisplayUsage.Cached != 40 {
		t.Fatalf("应保留上游 40：usage=%+v display=%+v", out.Usage, out.DisplayUsage)
	}
}

// TestWriteChatResponseDisplayUsageAnthropic 非流式 Anthropic 展示估算写入 cache_read_input_tokens。
func TestWriteChatResponseDisplayUsageAnthropic(t *testing.T) {
	body := `{"id":"chatcmpl-1","model":"m","choices":[{"message":{"role":"assistant","content":"hi"},"finish_reason":"stop"}],"usage":{"prompt_tokens":100,"completion_tokens":10,"total_tokens":110}}`
	at := &AttemptResult{HTTP: 200, Body: []byte(body)}
	w := httptest.NewRecorder()
	WriteChatResponseDisplayUsage(w, at, false, true, Usage{Prompt: 100, Completion: 10, Cached: 60, Total: 110}, sessionCacheSourceEstimate)
	if !strings.Contains(w.Body.String(), `"cache_read_input_tokens":60`) {
		t.Fatalf("Anthropic 响应应带估算 cache_read_input_tokens：%s", w.Body.String())
	}
	// 原 body 不得被就地改写（真实值留给计费）
	if strings.Contains(string(at.Body), `"cached_tokens":60`) {
		t.Fatalf("真实响应体不得被改写：%s", at.Body)
	}
}

// TestWriteChatResponseDisplayUsageResponses 非流式 Responses 展示估算写入 input_tokens_details。
func TestWriteChatResponseDisplayUsageResponses(t *testing.T) {
	body := `{"id":"chatcmpl-1","model":"m","choices":[{"message":{"role":"assistant","content":"hi"},"finish_reason":"stop"}],"usage":{"prompt_tokens":100,"completion_tokens":10,"total_tokens":110}}`
	at := &AttemptResult{HTTP: 200, Body: []byte(body)}
	w := httptest.NewRecorder()
	WriteChatResponseDisplayUsage(w, at, true, false, Usage{Prompt: 100, Completion: 10, Cached: 60, Total: 110}, sessionCacheSourceEstimate)
	if !strings.Contains(w.Body.String(), `"cached_tokens":60`) {
		t.Fatalf("Responses 响应应带估算 cached_tokens：%s", w.Body.String())
	}
}
