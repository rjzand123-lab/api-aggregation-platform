// 错误形状与脱敏用例。
package proto

import (
	"strings"
	"testing"
)

func TestErrorShapeOpenAI(t *testing.T) {
	e := &Error{Kind: KindInvalidRequest, Code: CodeMissingToolResult, Message: "工具调用缺少对应的工具结果", HTTPStatus: 400}
	status, body := e.ForClient("openai-chat")
	if status != 400 {
		t.Fatalf("status=%d 期望 400", status)
	}
	errObj, ok := body["error"].(map[string]any)
	if !ok {
		t.Fatalf("缺少 error 对象: %v", body)
	}
	if errObj["message"] != "工具调用缺少对应的工具结果" || errObj["type"] != "invalid_request" || errObj["code"] != CodeMissingToolResult {
		t.Fatalf("OpenAI 形状不符: %v", errObj)
	}
	// openai-responses / 裸 openai 同形状
	for _, p := range []string{"openai-responses", "openai", "openai-compat"} {
		_, b := e.ForClient(p)
		if _, ok := b["error"].(map[string]any); !ok {
			t.Fatalf("%s 缺少 error 对象: %v", p, b)
		}
	}
}

func TestErrorShapeAnthropic(t *testing.T) {
	e := &Error{Kind: KindRateLimit, Code: "rate_limited", Message: "请求过于频繁", HTTPStatus: 429}
	status, body := e.ForClient("anthropic-messages")
	if status != 429 {
		t.Fatalf("status=%d 期望 429", status)
	}
	if body["type"] != "error" {
		t.Fatalf("Anthropic 顶层 type 应为 error: %v", body)
	}
	errObj, ok := body["error"].(map[string]any)
	if !ok {
		t.Fatalf("缺少 error 对象: %v", body)
	}
	if errObj["type"] != "rate_limit" || errObj["message"] != "请求过于频繁" {
		t.Fatalf("Anthropic 形状不符: %v", errObj)
	}
	if _, exists := errObj["code"]; exists {
		t.Fatalf("Anthropic 错误体不应带 code 字段: %v", errObj)
	}
	// 裸 anthropic 同形状
	_, b := e.ForClient("anthropic")
	if b["type"] != "error" {
		t.Fatalf("anthropic 顶层 type 应为 error: %v", b)
	}
}

func TestErrorShapePlatform(t *testing.T) {
	e := &Error{Kind: KindAuth, Code: "unauthorized", Message: "未授权", HTTPStatus: 401}
	status, body := e.ForClient("admin-api")
	if status != 401 {
		t.Fatalf("status=%d 期望 401", status)
	}
	if body["ok"] != false {
		t.Fatalf("平台形状 ok 应为 false: %v", body)
	}
	errObj, ok := body["error"].(map[string]any)
	if !ok {
		t.Fatalf("缺少 error 对象: %v", body)
	}
	if errObj["code"] != "unauthorized" || errObj["message"] != "未授权" {
		t.Fatalf("平台形状不符: %v", errObj)
	}
}

func Test413AnthropicShape(t *testing.T) {
	e := &Error{Kind: KindInvalidRequest, Code: "request_too_large", Message: "请求体过大", HTTPStatus: 413}
	// /v1/messages 路由的入站协议是 anthropic-messages（调用方按路由识别后传规范名）
	status, body := e.ForClient("anthropic-messages")
	if status != 413 {
		t.Fatalf("status=%d 期望 413", status)
	}
	if body["type"] != "error" {
		t.Fatalf("/v1/messages 413 应为 Anthropic 形状: %v", body)
	}
	errObj := body["error"].(map[string]any)
	if errObj["message"] != "请求体过大" || errObj["type"] != "invalid_request" {
		t.Fatalf("413 文案不符: %v", errObj)
	}
	// 同一个错误在 OpenAI 端点仍是 OpenAI 形状
	_, b := e.ForClient("openai-chat")
	if _, ok := b["error"].(map[string]any); !ok {
		t.Fatalf("OpenAI 413 形状不符: %v", b)
	}
}

func TestClientErrorRedaction(t *testing.T) {
	// 内部错误带 Message 与上游原文时：对外必须脱敏，不泄漏上游 body
	e := &Error{
		Kind:     KindInternal,
		Code:     "upstream_boom",
		Message:  "dial tcp 10.0.0.8:443: connection refused；上游原文 sk-secret-123",
		Upstream: &UpstreamError{Status: 500, Body: "sk-secret-123 leaked upstream body"},
	}
	_, body := e.ForClient("openai-chat")
	errObj := body["error"].(map[string]any)
	if strings.Contains(errObj["message"].(string), "10.0.0.8") || strings.Contains(errObj["message"].(string), "sk-secret-123") {
		t.Fatalf("internal 错误泄漏了内部细节: %v", errObj["message"])
	}
	if strings.Contains(strings.Join(mapValues(body), " "), "sk-secret-123") {
		t.Fatalf("错误体泄漏了上游原文: %v", body)
	}
	// 空 Message 不能输出空文案
	for _, kind := range []ErrorKind{KindAuth, KindRateLimit, KindInvalidRequest, KindUpstream, KindUnsupported, KindTimeout, KindCanceled, KindInternal} {
		e := &Error{Kind: kind}
		_, b := e.ForClient("openai-chat")
		obj := b["error"].(map[string]any)
		if msg, _ := obj["message"].(string); msg == "" {
			t.Fatalf("Kind=%s 的对外 message 为空", kind)
		}
	}
	// 默认状态码按 Kind 推导
	cases := map[ErrorKind]int{
		KindInvalidRequest: 400, KindAuth: 401, KindRateLimit: 429, KindUnsupported: 501,
		KindTimeout: 504, KindCanceled: 499, KindUpstream: 502, KindInternal: 500,
	}
	for kind, want := range cases {
		status, _ := (&Error{Kind: kind}).ForClient("platform")
		if status != want {
			t.Fatalf("Kind=%s 默认 status=%d 期望 %d", kind, status, want)
		}
	}
}

// mapValues 把错误体扁平为字符串切片用于检查是否泄漏敏感内容
func mapValues(v any) []string {
	switch m := v.(type) {
	case map[string]any:
		var out []string
		for _, x := range m {
			out = append(out, mapValues(x)...)
		}
		return out
	case string:
		return []string{m}
	}
	return nil
}
