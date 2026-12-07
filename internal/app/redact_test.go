package app

import (
	"context"
	"errors"
	"net/url"
	"strings"
	"testing"
)

// TestRedactURL 只保留 scheme+host+path，query/fragment 抹成 ***；非 URL 文本不误伤。
func TestRedactURL(t *testing.T) {
	cases := []struct{ in, want string }{
		{"https://www.doubao.com/chat/completion?msToken=SECRET&x=1", "https://www.doubao.com/chat/completion?***"},
		{"http://host/path", "http://host/path"},
		{"dial tcp 1.2.3.4:443: i/o timeout", "dial tcp 1.2.3.4:443: i/o timeout"},
		{"", ""},
	}
	for _, c := range cases {
		if got := redactURL(c.in); got != c.want {
			t.Fatalf("redactURL(%q)=%q，期望 %q", c.in, got, c.want)
		}
	}
}

// TestRedactURLError *url.Error 的 URL 必须脱敏，且内层错误链（errors.Is）保持可用。
func TestRedactURLError(t *testing.T) {
	orig := &url.Error{Op: "Post", URL: "https://h/p?msToken=SECRET", Err: errors.New("i/o timeout")}
	got := redactURLError(orig).Error()
	if strings.Contains(got, "SECRET") || strings.Contains(got, "msToken") {
		t.Fatalf("凭据未脱敏：%s", got)
	}
	if !strings.Contains(got, "https://h/p") {
		t.Fatalf("scheme+host+path 应保留：%s", got)
	}
	// 非 url.Error 原样返回（避免误伤）
	plain := errors.New("boom")
	if redactURLError(plain) != plain {
		t.Fatal("非 url.Error 不应被改写")
	}
	// 脱敏后 errors.Is 仍能穿透到 context.DeadlineExceeded
	wrapped := &url.Error{Op: "Post", URL: "https://h/p?a=1", Err: context.DeadlineExceeded}
	if !errors.Is(redactURLError(wrapped), context.DeadlineExceeded) {
		t.Fatal("脱敏后应仍匹配 context.DeadlineExceeded（内层错误链不能断）")
	}
}
