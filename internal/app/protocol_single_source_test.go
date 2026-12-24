// 协议清单单一来源与 BuildRequest 分派注册的锁定测试（不触达网络）。
package app

import (
	"strings"
	"testing"

	"aiapigo/internal/proto"
)

func TestRelayProtocolsDerivedFromProto(t *testing.T) {
	got := RelayProtocols()
	want := proto.RelayProtocols()
	if len(got) != len(want) {
		t.Fatalf("RelayProtocols 数量不一致: got=%v want=%v", got, want)
	}
	for _, p := range []string{"trae", "kiro", "workbuddy", "gemini-cli", "qoder", "qwen-code", "iflow", "doubao"} {
		if !got[p] {
			t.Fatalf("RelayProtocols 缺少 %q: %v", p, got)
		}
	}
	if len(got) != 8 {
		t.Fatalf("RelayProtocols 应恰有 8 个，got=%v", got)
	}
}

func TestRelayAccountProtocolsOrder(t *testing.T) {
	want := []string{"trae", "workbuddy", "qoder", "doubao"}
	if len(relayAccountProtocols) != len(want) {
		t.Fatalf("relayAccountProtocols=%v want=%v", relayAccountProtocols, want)
	}
	for i, p := range want {
		if relayAccountProtocols[i] != p {
			t.Fatalf("relayAccountProtocols[%d]=%q want %q", i, relayAccountProtocols[i], p)
		}
	}
	if got := proto.RelayAccountProtocols(); strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("proto.RelayAccountProtocols=%v want %v", got, want)
	}
	if relayAccountProtocolSQL != "'trae', 'workbuddy', 'qoder', 'doubao'" {
		t.Fatalf("relayAccountProtocolSQL=%q", relayAccountProtocolSQL)
	}
}

func TestResponseSideUnsupportedKiro(t *testing.T) {
	if !ResponseSideUnsupported("kiro") {
		t.Fatal("kiro 应返回 true")
	}
	if ResponseSideUnsupported("  KIRO ") == false {
		t.Fatal("kiro 大小写/空白应归一后返回 true")
	}
	for _, p := range []string{"openai", "anthropic", "trae", "workbuddy", "qoder", "doubao", "gemini-cli", "qwen-code", "iflow"} {
		if ResponseSideUnsupported(p) {
			t.Fatalf("%q 不应返回 true", p)
		}
	}
	if !ResponseSideUnsupported("kiro") || proto.ResponseSideUnsupported("kiro") != true {
		t.Fatal("ResponseSideUnsupported 应与 proto 派生一致")
	}
}

func TestDispatchTablesMatchProtoRegistry(t *testing.T) {
	requestSide := map[string]bool{}
	for _, d := range proto.All() {
		if d.Capability.RequestSide {
			requestSide[d.Name] = true
		}
	}
	for p := range upstreamBuildHandlers {
		if !requestSide[p] {
			t.Fatalf("处理器 %q 未在 proto 注册为请求侧协议", p)
		}
	}
	for p := range requestSide {
		if _, ok := upstreamBuildHandlers[p]; !ok {
			t.Fatalf("请求侧协议 %q 缺少 BuildRequest 处理器", p)
		}
	}
	for p := range credentialCheckers {
		if _, ok := proto.Lookup(p); !ok {
			t.Fatalf("凭据校验键 %q 未在 proto 注册", p)
		}
		if !requestSide[p] {
			t.Fatalf("凭据校验键 %q 不是请求侧协议", p)
		}
	}
	for p := range requestSide {
		if p == "openai" || p == "anthropic" {
			continue
		}
		if _, ok := credentialCheckers[p]; !ok {
			t.Fatalf("请求侧协议 %q 缺少凭据校验", p)
		}
	}
}

func TestBuildRequestUnknownAndDefaultProtocol(t *testing.T) {
	a := &App{}
	if _, err := a.BuildRequest(map[string]any{"protocol": "nope"}, "k", map[string]any{}, false); err == nil ||
		!strings.Contains(err.Error(), `upstream: protocol "nope" 暂未在 Go 侧实现（该渠道仍需使用 PHP 版本）`) {
		t.Fatalf("未知协议错误文案变化: %v", err)
	}
	// 空协议按 openai 分派
	up, err := (&App{}).BuildRequest(map[string]any{"base_url": "https://x/", "protocol": "  "}, "k", map[string]any{
		"model": "m", "messages": []any{map[string]any{"role": "user", "content": "hi"}},
	}, true)
	if err != nil || up == nil || up.URL != "https://x" || up.header("Authorization") != "Bearer k" {
		t.Fatalf("空 protocol 应回退 openai: up=%+v err=%v", up, err)
	}
}

func TestBuildRequestStripsInternalKeys(t *testing.T) {
	body := map[string]any{
		"model":        "m",
		"messages":     []any{map[string]any{"role": "user", "content": "hi"}},
		trimCtxKey:     true,
		thinkPolicyKey: "convert_only",
	}
	up, err := (&App{}).BuildRequest(map[string]any{"base_url": "https://x", "protocol": "openai"}, "k", body, false)
	if err != nil || up == nil {
		t.Fatalf("build: %v", err)
	}
	for _, k := range []string{trimCtxKey, thinkPolicyKey} {
		if _, ok := body[k]; ok {
			t.Fatalf("私有键 %q 未从 body 剔除", k)
		}
		if strings.Contains(string(up.Payload), k) {
			t.Fatalf("私有键 %q 泄漏进 payload", k)
		}
	}
}

func TestBuildRequestProtocolErrors(t *testing.T) {
	cases := []struct {
		protocol string
		key      string
		want     string
	}{
		{"trae", "", "Trae 渠道凭据不可用：缺少 token/gateway/appId，请重新上传 storage.json"},
		{"kiro", "", "Kiro 渠道凭据不可用：请重新做设备码登录"},
		{"qwen-code", "", "Qwen Code 渠道凭据不可用：缺少 accessToken，请重新做设备码登录"},
		{"qoder", "", "Qoder 渠道凭据不可用：缺少 token/uid，请重新做 PAT 登录"},
		{"iflow", "", "iFlow 渠道凭据不可用：请填写有效 API Key"},
		{"doubao", "", "豆包渠道凭据不可用：缺少必需 cookie（sessionid / sessionid_ss / sid_tt / uid_tt）"},
		{"alipay", " short ", "支付宝渠道凭据不可用：请填写有效 API Key"},
		{"gemini-cli", "", "Gemini CLI 渠道凭据不可用：缺少 access_token，请重新粘贴 oauth_creds.json"},
	}
	for _, c := range cases {
		t.Run(c.protocol, func(t *testing.T) {
			up, err := (&App{}).BuildRequest(map[string]any{"base_url": "https://x", "protocol": c.protocol}, c.key, map[string]any{}, false)
			if err == nil || up != nil || err.Error() != c.want {
				t.Fatalf("err=%v up=%+v want=%q", err, up, c.want)
			}
		})
	}
}
