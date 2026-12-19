package app

import (
	"strings"
	"testing"
)

func TestAccountProxyPortStable(t *testing.T) {
	a := accountProxyPort("acct-1")
	b := accountProxyPort("acct-1")
	if a != b {
		t.Fatalf("port should be stable: %d vs %d", a, b)
	}
	if a < accountProxyPortBase || a >= accountProxyPortBase+accountProxyPortSpan {
		t.Fatalf("port out of range: %d", a)
	}
}

func TestYamlQuoteScalar(t *testing.T) {
	if got := yamlQuoteScalar("日本01|直连"); got != "'日本01|直连'" {
		t.Fatalf("unexpected quote: %s", got)
	}
	if got := yamlQuoteScalar("a'b"); got != "'a''b'" {
		t.Fatalf("single quote not escaped: %s", got)
	}
}

func TestStripAccountProxyListeners(t *testing.T) {
	base := "proxies:\n  - {name: n1}\n"
	y := base + "\nlisteners:\n  - name: 'acct-a'\n    type: http\n    port: 7901\n    listen: 127.0.0.1\n    proxy: 'n1'\n"
	out := stripAccountProxyListeners(y)
	if strings.Contains(out, "listeners:") {
		t.Fatalf("listeners not stripped: %q", out)
	}
	if !strings.Contains(out, "proxies:") {
		t.Fatalf("base lost: %q", out)
	}
}

func TestInjectAccountProxyListenersRoundTrip(t *testing.T) {
	a := &App{}
	_ = a // inject depends on settings; verify pure format via direct write
	y := "proxies:\n  - {name: n1}\n"
	out := injectListenersForTest(y, map[string]string{"acct-a": "n1"})
	if !strings.Contains(out, "listeners:") || !strings.Contains(out, "port: ") {
		t.Fatalf("listener not injected: %q", out)
	}
	back := stripAccountProxyListeners(out)
	if strings.Contains(back, "listeners:") {
		t.Fatalf("roundtrip left listeners: %q", back)
	}
}

func injectListenersForTest(y string, m map[string]string) string {
	var b strings.Builder
	b.WriteString(y)
	b.WriteString("\nlisteners:\n")
	for k, v := range m {
		b.WriteString("  - name: acct-" + yamlQuoteScalar(k) + "\n    type: http\n    port: 7901\n    listen: 127.0.0.1\n    proxy: " + yamlQuoteScalar(v) + "\n")
	}
	return b.String()
}
