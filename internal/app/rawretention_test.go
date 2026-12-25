// 请求原文保留的脱敏纯函数测试（不依赖 DB）。
package app

import (
	"encoding/json"
	"strings"
	"testing"
)

// TestRedactRawRequestBodyDefault 默认不保留提示词：凭据脱敏 + 正文占位
func TestRedactRawRequestBodyDefault(t *testing.T) {
	body := map[string]any{
		"model": "m1",
		"messages": []any{
			map[string]any{"role": "user", "content": "我的秘密提示词"},
			map[string]any{"role": "assistant", "content": []any{
				map[string]any{"type": "text", "text": "回复内容"},
				map[string]any{"type": "image_url", "image_url": map[string]any{"url": "http://x"}},
			}},
		},
		"Authorization": "Bearer sk-secret",
		"cookie":        "sid=abc",
		"headers": map[string]any{
			"X-API-Key": "k-123",
			"X-normal":  "keep",
		},
	}
	out, redacted := redactRawRequestBody(body, false)
	if !redacted {
		t.Fatal("默认应替换提示词正文并标记 redacted")
	}
	raw := mustJSON(t, out)
	if strings.Contains(raw, "Bearer sk-secret") || strings.Contains(raw, "sid=abc") || strings.Contains(raw, "k-123") {
		t.Errorf("凭据未脱敏: %s", raw)
	}
	if strings.Contains(raw, "我的秘密提示词") || strings.Contains(raw, "回复内容") {
		t.Errorf("提示词正文未替换占位: %s", raw)
	}
	if !strings.Contains(raw, "keep") {
		t.Errorf("非敏感字段应保留: %s", raw)
	}
	if !strings.Contains(raw, "image_url") {
		t.Errorf("多模态块结构应保留: %s", raw)
	}
	// 原对象不得被修改
	if body["Authorization"] != "Bearer sk-secret" {
		t.Error("脱敏不应修改入参")
	}
}

// TestRedactRawRequestBodyStorePrompt 开启提示词保留时不替换正文，但凭据仍脱敏
func TestRedactRawRequestBodyStorePrompt(t *testing.T) {
	body := map[string]any{
		"messages":     []any{map[string]any{"role": "user", "content": "需要保留的提示词"}},
		"cookie":       "a=b",
		"x-api-key":    "secret",
		"x-normal-key": "ok",
	}
	out, redacted := redactRawRequestBody(body, true)
	if redacted {
		t.Fatal("开启提示词保留时不应标记 redacted")
	}
	raw := mustJSON(t, out)
	if !strings.Contains(raw, "需要保留的提示词") {
		t.Errorf("开启后提示词正文应保留: %s", raw)
	}
	if strings.Contains(raw, "a=b") || strings.Contains(raw, "secret") {
		t.Errorf("凭据仍须脱敏: %s", raw)
	}
	if !strings.Contains(raw, "ok") {
		t.Errorf("普通字段应保留: %s", raw)
	}
}

// TestRawRequestSensitiveKey 敏感键识别（大小写与前缀）
func TestRawRequestSensitiveKey(t *testing.T) {
	cases := map[string]bool{
		"Authorization": true,
		"COOKIE":        true,
		"x-api-key":     true,
		"api_key":       true,
		"access_token":  true,
		"x-normal-key":  false,
		"model":         false,
		"":              false,
	}
	for k, want := range cases {
		if got := rawRequestIsSensitiveKey(k); got != want {
			t.Errorf("rawRequestIsSensitiveKey(%q)=%v want %v", k, got, want)
		}
	}
}

func mustJSON(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("json marshal: %v", err)
	}
	return string(b)
}
