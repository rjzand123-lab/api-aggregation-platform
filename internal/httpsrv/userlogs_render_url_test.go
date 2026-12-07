package httpsrv

import (
	"strings"
	"testing"
)

// TestUserLogSafeError_RedactsURLQuery 用户端错误文案里的 URL query 凭据必须被抹掉。
func TestUserLogSafeError_RedactsURLQuery(t *testing.T) {
	in := `Post "https://www.doubao.com/chat/completion?msToken=SECRET123&x=1": context deadline exceeded`
	got := userLogSafeError(in)
	if strings.Contains(got, "SECRET123") || strings.Contains(got, "msToken") {
		t.Fatalf("★ URL query 凭据泄露给用户：%s", got)
	}
	if !strings.Contains(got, "https://www.doubao.com/chat/completion") {
		t.Fatalf("URL 主体应保留以便排查：%s", got)
	}
}

// TestUserLogSafeError_PreservesPlainURL 无 query 的 URL 原样保留。
func TestUserLogSafeError_PreservesPlainURL(t *testing.T) {
	in := "上游请求失败：https://api.example.com/v1/chat"
	if got := userLogSafeError(in); !strings.Contains(got, "https://api.example.com/v1/chat") {
		t.Fatalf("无 query 的 URL 不应被改写：%s", got)
	}
}
