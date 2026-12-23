// 请求来源 IP 三值快照的回归测试（2026-12-11）。
//
// 钉住的不变式（都是「判错不报错、只是看不出被绕了限速」的类型）：
//  1. Final 必须与 ResolveClientIP 完全一致（限速键用的就是它，不能分叉）
//  2. 客户端自带 X-Forwarded-For 时必须被识别为「疑似代理」
//  3. 正常链路（frpc 追加的 XFF）不得误报为疑似代理
package app

import (
	"context"
	"net/http"
	"testing"
)

// newIPTestApp 造一个最小 App（不连库、不接缓存）
//
// 不接 DB 时 SettingGet 一律返回缺省值——这正好是我们要测的场景：
// frp_mode 缺省为 1（生产就是 FRP 部署），cdn_mode 缺省为 off。
func newIPTestApp(t *testing.T) *App {
	t.Helper()
	return &App{}
}

// TestResolveIPInfoMatchesResolveClientIP 最终 IP 必须与限速用的判定同源
func TestResolveIPInfoMatchesResolveClientIP(t *testing.T) {
	a := newIPTestApp(t)
	h := http.Header{}
	// frpc 追加后的 XFF：客户端伪造值, 真实客户端, 本机
	h.Set("X-Forwarded-For", "1.2.3.4, 61.170.77.45, 127.0.0.1")

	info := ResolveIPInfo(h, "127.0.0.1:1234", a)
	want := ResolveClientIP(h, "127.0.0.1:1234", a, nil)
	if info.Final != want {
		t.Fatalf("Final 必须与 ResolveClientIP 一致：got %q want %q", info.Final, want)
	}
	// frp 链路：跳过内网/本机，取最靠右的可信地址
	if info.Final != "61.170.77.45" {
		t.Fatalf("FRP 链路应认定 61.170.77.45，实际 %q", info.Final)
	}
	if info.Direct != "127.0.0.1" {
		t.Fatalf("Direct 应为去掉端口的直连地址，实际 %q", info.Direct)
	}
}

// TestProxySuspectedDetectsForgedHeader 客户端自带 XFF 必须被判为疑似代理
func TestProxySuspectedDetectsForgedHeader(t *testing.T) {
	a := newIPTestApp(t)
	h := http.Header{}
	// 客户端自带 9.9.9.9（伪造），frps 追加真实 IP，nginx 追加本机
	h.Set("X-Forwarded-For", "9.9.9.9, 61.170.77.45, 127.0.0.1")

	info := ResolveIPInfo(h, "127.0.0.1:1234", a)
	if !info.ProxySuspected() {
		t.Fatalf("代理头最左一跳(%q)与认定 IP(%q)不一致，应判为疑似代理",
			info.Forwarded, info.Final)
	}
}

// TestProxySuspectedFalseForNormalChain 正常链路不得误报
func TestProxySuspectedFalseForNormalChain(t *testing.T) {
	a := newIPTestApp(t)
	h := http.Header{}
	// 未开 CDN 模式：只认直连地址，且请求头里没有伪造值
	info := ResolveIPInfo(h, "61.170.77.45:5555", a)
	if info.ProxySuspected() {
		t.Fatalf("没有代理头时不得判为疑似代理：%+v", info)
	}
	if info.Final != "61.170.77.45" {
		t.Fatalf("应直接采用来源地址，实际 %q", info.Final)
	}
}

// TestIPInfoContextRoundTrip context 传递必须原样返回
func TestIPInfoContextRoundTrip(t *testing.T) {
	in := IPInfo{Final: "1.2.3.4", Direct: "127.0.0.1", Forwarded: "1.2.3.4"}
	ctx := WithIPInfo(context.Background(), in)
	got := IPInfoFrom(ctx)
	if got != in {
		t.Fatalf("context 往返失真：got %+v want %+v", got, in)
	}
}

// TestIPInfoFromEmptyContext 无快照时返回零值，不 panic
func TestIPInfoFromEmptyContext(t *testing.T) {
	if got := IPInfoFrom(context.Background()); got.Final != "" {
		t.Fatalf("空上下文应返回零值，实际 %+v", got)
	}
}
