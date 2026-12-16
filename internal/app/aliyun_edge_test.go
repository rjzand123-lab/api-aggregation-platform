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
