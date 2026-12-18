// 阿里云边缘节点过滤测试：边缘节点不得被当成用户 IP。
package app

import (
	"net/http"
	"testing"
)

// TestFRPClientIPSkipsAliyunEdge 全球模式下 XFF 中间跳是阿里云边缘节点时，要跳到最左的真实来源
func TestFRPClientIPSkipsAliyunEdge(t *testing.T) {
	a := newIPTestApp(t)
	h := http.Header{}
	h.Set("X-Forwarded-For", "45.207.212.234, 163.181.140.157, 127.0.0.1")

	got := a.frpClientIP(h, "127.0.0.1")
	if got != "45.207.212.234" {
		t.Fatalf("应跳过阿里云边缘节点 163.181.140.157，实际 %q", got)
	}
}

// TestFRPClientIPKeepsRealUser 普通用户地址不得被边缘网段误伤
func TestFRPClientIPKeepsRealUser(t *testing.T) {
	a := newIPTestApp(t)
	h := http.Header{}
	h.Set("X-Forwarded-For", "61.170.77.45, 127.0.0.1")

	if got := a.frpClientIP(h, "127.0.0.1"); got != "61.170.77.45" {
		t.Fatalf("普通用户地址应原样认定，实际 %q", got)
	}
}

// TestIsAliyunEdgeIP 内置网段命中与不命中
func TestIsAliyunEdgeIP(t *testing.T) {
	if !isAliyunEdgeIP("163.181.140.157") {
		t.Fatal("163.181.140.157 应判为阿里云边缘节点")
	}
	if isAliyunEdgeIP("61.170.77.45") {
		t.Fatal("61.170.77.45 不应判为阿里云边缘节点")
	}
	if !isAliyunEdgeIP("2404:2280:1f0::1") {
		t.Fatal("2404:2280:1f0::1 应判为阿里云边缘节点")
	}
}

// TestFRPClientIPSkipsCloudflare 接入 Cloudflare 后，边缘节点同样不得被当成用户 IP
func TestFRPClientIPSkipsCloudflare(t *testing.T) {
	a := newIPTestApp(t)
	h := http.Header{}
	h.Set("X-Forwarded-For", "61.170.77.45, 172.70.100.5, 127.0.0.1")

	if got := a.frpClientIP(h, "127.0.0.1"); got != "61.170.77.45" {
		t.Fatalf("应跳过 Cloudflare 边缘节点 172.70.100.5，实际 %q", got)
	}
}

// TestIsCloudflareEdgeIP 内置网段命中与不命中
func TestIsCloudflareEdgeIP(t *testing.T) {
	if !isCloudflareEdgeIP("172.70.100.5") {
		t.Fatal("172.70.100.5 应判为 Cloudflare 边缘节点")
	}
	if !isCloudflareEdgeIP("104.16.0.1") {
		t.Fatal("104.16.0.1 应判为 Cloudflare 边缘节点")
	}
	if isCloudflareEdgeIP("61.170.77.45") {
		t.Fatal("61.170.77.45 不应判为 Cloudflare 边缘节点")
	}
}
