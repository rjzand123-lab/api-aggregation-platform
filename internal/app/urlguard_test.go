package app

import "testing"

// TestUrlGuardBlocksSSRF 所有经典 SSRF 向量必须被拦
func TestUrlGuardBlocksSSRF(t *testing.T) {
	blocked := []string{
		"http://127.0.0.1:6379/",
		"http://localhost/admin",
		"http://169.254.169.254/latest/meta-data/",
		"http://192.168.1.1/",
		"http://10.0.0.5:8080/",
		"http://172.16.0.1/",
		"file:///etc/passwd",
		"gopher://127.0.0.1:6379/_INFO",
		"dict://127.0.0.1:11211/",
		"http://[::1]/",
		"http://0.0.0.0/",
		"http://1.2.3.4.nip.io/",
		"http://foo.localhost/",
		"http://metadata/",         // 单标签
		"http://127.0.0.1.nip.io/", // 编码 IP
	}
	for _, u := range blocked {
		if msg := UrlGuardError(u, "API 地址"); msg == "" {
			t.Errorf("必须拦截但放行了: %s", u)
		} else {
			t.Logf("拦截 %-45s → %s", u, msg)
		}
	}
}

// TestUrlGuardAllowsPublic 正常公网地址必须放行
func TestUrlGuardAllowsPublic(t *testing.T) {
	allowed := []string{
		"https://api.deepseek.com/v1/chat/completions",
		"https://api.openai.com/v1/chat/completions",
		"http://api.example.com:8080/v1",
		"https://generativelanguage.googleapis.com/v1beta/openai/chat/completions",
	}
	for _, u := range allowed {
		if msg := UrlGuardError(u, "API 地址"); msg != "" {
			t.Errorf("误拦了合法地址 %s: %s", u, msg)
		}
	}
}

// TestUrlGuardPortWhitelist 非白名单端口必须拒绝
func TestUrlGuardPortWhitelist(t *testing.T) {
	if msg := UrlGuardError("http://api.example.com:6379/v1", "API 地址"); msg == "" {
		t.Error("6379 端口必须被拒绝")
	}
	if msg := UrlGuardError("http://api.example.com:22/v1", "API 地址"); msg == "" {
		t.Error("22 端口必须被拒绝")
	}
	if msg := UrlGuardError("http://api.example.com:8443/v1", "API 地址"); msg != "" {
		t.Errorf("8443 在白名单内，不应拒绝: %s", msg)
	}
}

// TestUrlGuardProtocol 非 http(s) 协议必须拒绝
func TestUrlGuardProtocol(t *testing.T) {
	for _, u := range []string{"ftp://x.com/", "file:///tmp/a", "gopher://x.com/", "javascript:alert(1)"} {
		if msg := UrlGuardError(u, "API 地址"); msg == "" {
			t.Errorf("协议必须被拒绝: %s", u)
		}
	}
}
