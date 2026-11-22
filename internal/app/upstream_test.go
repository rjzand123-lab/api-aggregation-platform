package app

import (
	"encoding/json"
	"testing"
)

// TestAnthropicConvertAgainstPHP 用 PHP 的 chat_request_to_anthropic 逐字段对拍

func escapeSingle(s string) string {
	out := ""
	for _, c := range s {
		if c == '\'' || c == '\\' {
			out += "\\" + string(c)
		} else {
			out += string(c)
		}
	}
	return out
}

// TestBuildRequestOpenAI 验证 openai 协议请求组装
func TestBuildRequestOpenAI(t *testing.T) {
	a := testApp(t)
	src := map[string]any{"base_url": "https://api.example.com/v1/chat/completions", "protocol": "openai"}
	up, err := a.BuildRequest(src, "sk-test", map[string]any{
		"model":    "gpt-test",
		"messages": []any{map[string]any{"role": "user", "content": "hi"}},
	}, true)
	if err != nil {
		t.Fatal(err)
	}
	if up.URL != "https://api.example.com/v1/chat/completions" {
		t.Errorf("url = %s", up.URL)
	}
	if got := up.header("Authorization"); got != "Bearer sk-test" {
		t.Errorf("auth = %q", got)
	}
	var body map[string]any
	if err := json.Unmarshal(up.Payload, &body); err != nil {
		t.Fatalf("payload not json: %v", err)
	}
	if body["stream"] != true {
		t.Errorf("stream not set")
	}
	t.Logf("payload = %s", up.Payload)
}

// TestEncodeJSONNeverEmpty 非法 UTF-8 绝不能静默发空 body（知识库事故）
func TestEncodeJSONNeverEmpty(t *testing.T) {
	// 合法但含非法 UTF-8 的字符串
	bad := map[string]any{"messages": []any{map[string]any{"role": "user", "content": string([]byte{0xff, 0xfe})}}}
	b, err := encodeJSON(bad)
	if err != nil {
		t.Logf("正确拒绝非法 UTF-8: %v", err)
		return
	}
	if len(b) == 0 {
		t.Fatal("empty body produced — 绝不允许")
	}
	t.Logf("编码结果 %d 字节", len(b))
}
