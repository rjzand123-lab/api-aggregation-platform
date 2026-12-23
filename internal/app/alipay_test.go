// 支付宝协议（protocol=alipay）的单元测试：凭据解析、provider 字段校验与模型目录解析。
package app

import (
	"strings"
	"testing"
)

func TestAlipayParseCredential(t *testing.T) {
	if c := AlipayParseCredential("sk-12345678"); c == nil || c.APIKey != "sk-12345678" {
		t.Fatalf("raw key should parse: %+v", c)
	}
	if c := AlipayParseCredential(`{"apiKey":"sk-abcdefgh"}`); c == nil || c.APIKey != "sk-abcdefgh" {
		t.Fatalf("json key should parse: %+v", c)
	}
	if c := AlipayParseCredential(" short "); c != nil {
		t.Fatalf("too short key should be rejected: %+v", c)
	}
	if c := AlipayParseCredential("sk-1234\n5678"); c != nil {
		t.Fatalf("key with newline should be rejected")
	}
}

func TestAlipayNormalizeProvider(t *testing.T) {
	cases := []struct {
		name string
		body map[string]any
		want string
	}{
		{"absent", map[string]any{"model": "m"}, ""},
		{"only", map[string]any{"provider": map[string]any{"only": []any{"antdigital"}}}, ""},
		{"order", map[string]any{"provider": map[string]any{"order": []any{"deepseek", "antdigital"}}}, ""},
		{"string rejected", map[string]any{"provider": "DeepSeek"}, "provider 必须是对象"},
		{"empty array rejected", map[string]any{"provider": map[string]any{"only": []any{}}}, "不能为空数组"},
		{"bad char rejected", map[string]any{"provider": map[string]any{"only": []any{"deep seek"}}}, "不合法"},
		{"unknown field rejected", map[string]any{"provider": map[string]any{"prefer": []any{"antdigital"}}}, "只支持 only/order"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := alipayNormalizeProvider(c.body)
			if c.want == "" && got != "" {
				t.Fatalf("want ok, got %q", got)
			}
			if c.want != "" && !strings.Contains(got, c.want) {
				t.Fatalf("want error containing %q, got %q", c.want, got)
			}
		})
	}
}

func TestAlipayParseCatalog(t *testing.T) {
	body := []byte(`{"success":true,"data":{"items":[{"name":"deepseek-v4.1-flash-1214","displayName":"DeepSeek-V4.1-Flash-1214","inPrice":1.5,"outPrice":"3","contextLength":131072,"providers":[{"providerName":"antdigital","providerDisplayName":"蚂蚁数字科技"},{"providerName":"deepseek"}]}]}}`)
	items := AlipayParseCatalog(body)
	if len(items) != 1 {
		t.Fatalf("want 1 item, got %d", len(items))
	}
	if items[0].ID != "deepseek-v4.1-flash-1214" || items[0].InPrice != "1.5" || items[0].OutPrice != "3" {
		t.Fatalf("bad item: %+v", items[0])
	}
	if len(items[0].Providers) != 2 || items[0].Providers[0].ProviderName != "antdigital" || items[0].Providers[1].ProviderName != "deepseek" {
		t.Fatalf("bad providers: %+v", items[0].Providers)
	}
}

func TestAlipaySettingsParse(t *testing.T) {
	if s, msg := AlipayParseSettings(""); s != nil || msg != "" {
		t.Fatalf("empty want nil, got %#v %q", s, msg)
	}
	for _, bad := range []string{`not-json`, `{"foo":1}`, `{"models":{"m1":[]}}`, `{"models":{"m1":["bad name"]}}`, `{"models":{"m 1":["deepseek"]}}`} {
		if _, msg := AlipayParseSettings(bad); msg == "" && bad != `{"models":{"m1":[]}}` {
			t.Fatalf("want error for %s", bad)
		}
	}
	s, msg := AlipayParseSettings(`{"models":{"deepseek-v4.1-flash-1214":["deepseek","antdigital"]}}`)
	if msg != "" || s == nil || len(s.Models["deepseek-v4.1-flash-1214"]) != 2 {
		t.Fatalf("valid settings reject: %q %#v", msg, s)
	}
	if js, msg := AlipaySettingsJSON(`{"models":{"m1":["antdigital"]}}`); msg != "" || js == "" {
		t.Fatalf("json roundtrip failed: %q", msg)
	}
	if o := AlipayProviderOrderForModel(map[string]any{"alipay_json": `{"models":{"m1":["antdigital"]}}`}, "m1"); len(o) != 1 || o[0] != "antdigital" {
		t.Fatalf("order mismatch %v", o)
	}
}

// TestAlipayBuildRequestUsesSettingsOrder 渠道设置里配了模型的厂商顺序时，
// 自动补的 provider.order 必须能通过校验，不能报「provider.order 必须是厂商名数组」。
func TestAlipayBuildRequestUsesSettingsOrder(t *testing.T) {
	a := &App{}
	src := map[string]any{"alipay_json": `{"models":{"deepseek-v4.1-flash-1214":["deepseek"]}}`}
	cred := &AlipayCredential{APIKey: "ak-test"}
	req, err := a.AlipayBuildRequest(src, cred, map[string]any{"model": "deepseek-v4.1-flash-1214"}, false)
	if err != nil {
		t.Fatalf("build request: %v", err)
	}
	if !strings.Contains(string(req.Payload), `"provider":{"order":["deepseek"]}`) {
		t.Fatalf("payload missing provider.order: %s", req.Payload)
	}
}
