package app

import (
	"strings"
	"testing"
)

// TestWorkBuddyParseSseUsageTokens 测速只认流里 usage.completion_tokens，拿不到返回 false。
func TestWorkBuddyParseSseUsageTokens(t *testing.T) {
	sse := []byte("data: {\"choices\":[{\"delta\":{\"content\":\"hi\"}}]}\n\n" +
		"data: {\"usage\":{\"completion_tokens\":42,\"prompt_tokens\":9}}\n\n" +
		"data: [DONE]\n")
	n, ok := workbuddyParseSseUsageTokens(sse)
	if !ok || n != 42 {
		t.Fatalf("token 数不对：n=%d ok=%v", n, ok)
	}
	if _, ok := workbuddyParseSseUsageTokens([]byte("data: {\"choices\":[]}\n")); ok {
		t.Fatal("没有 usage 不该报成功")
	}
}

// TestWorkBuddyTpsBody 测速请求体要 max_tokens=256 且 stream=true。
func TestWorkBuddyTpsBody(t *testing.T) {
	b := string(workbuddyTpsBody("m1"))
	if !strings.Contains(b, `"max_tokens":256`) || !strings.Contains(b, `"stream":true`) || !strings.Contains(b, `"model":"m1"`) {
		t.Fatalf("测速请求体不对：%s", b)
	}
}
