package app

import "testing"

func TestIsDSHClient(t *testing.T) {
	yes := []string{
		"deepseek-harness/1.27.1 (+https://github.com/deepseek-ai/deepseek-harness)",
		"DeepSeek-Harness/0.1 (+x)",
		"curl/8.0 deepseek-harness/1.0",
	}
	for _, ua := range yes {
		if !IsDSHClient(ua) {
			t.Fatalf("%q 应判定为 dsh", ua)
		}
	}
	for _, ua := range []string{"", "curl/8.0", "OpenAI/Python 1.0", "node-fetch/1.0"} {
		if IsDSHClient(ua) {
			t.Fatalf("%q 不应判定为 dsh", ua)
		}
	}
}

func TestNeedSessionID(t *testing.T) {
	dsh := "deepseek-harness/1.0 (+https://x)"
	withHeader := map[string]string{"X-Session-Id": "abc"}
	empty := map[string]string{}

	// 默认（全局强制、密钥未表态）：dsh 无头 → 拒绝
	a := newCtxTestApp(map[string]string{})
	if !a.NeedSessionID(dsh, empty, map[string]any{}) {
		t.Fatal("dsh 且无会话头时应要求会话 ID")
	}
	// 带了头就放行
	if a.NeedSessionID(dsh, withHeader, map[string]any{}) {
		t.Fatal("带了会话头不应再拒绝")
	}
	// 非 dsh 不受影响
	if a.NeedSessionID("curl/8.0", empty, map[string]any{}) {
		t.Fatal("非 dsh 客户端不应被拦")
	}
	// 密钥显式接受随机分配 → 放行
	if a.NeedSessionID(dsh, empty, map[string]any{"dsh_session_accept": 1}) {
		t.Fatal("密钥接受随机分配后应放行")
	}
	// 密钥显式拒绝 + 全局关闭 → 仍拒绝（用户的明确表态优先于全局默认）
	off := newCtxTestApp(map[string]string{SettingDSHSessionEnforce: "0"})
	if !off.NeedSessionID(dsh, empty, map[string]any{"dsh_session_accept": 0}) {
		t.Fatal("密钥显式拒绝应优先于全局关闭，仍要拦")
	}
	// 全局关闭 + 密钥跟随 → 放行
	if off.NeedSessionID(dsh, empty, map[string]any{}) {
		t.Fatal("全局关闭且密钥跟随时应放行")
	}
}

func TestNeedSessionIDForSource(t *testing.T) {
	dsh := "deepseek-harness/1.0 (+https://x)"
	empty := map[string]string{}
	key := map[string]any{}

	// 全局粘性关闭（默认）：即使 dsh 无头也不拦——随机渠道不需要会话
	off := newCtxTestApp(map[string]string{})
	if off.NeedSessionIDForSource(nil, dsh, empty, key) {
		t.Fatal("渠道未开粘性时不应拦")
	}
	// 源级显式开启粘性 → 拦
	on := newCtxTestApp(map[string]string{})
	srcOn := map[string]any{"session_affinity": 1}
	if !on.NeedSessionIDForSource(srcOn, dsh, empty, key) {
		t.Fatal("源级开启粘性后，dsh 无头应拦")
	}
	// 全局开启、源级显式关闭 → 不拦（源覆盖优先）
	globalOn := newCtxTestApp(map[string]string{SettingSessionAffinity: "1"})
	srcOff := map[string]any{"session_affinity": 0}
	if globalOn.NeedSessionIDForSource(srcOff, dsh, empty, key) {
		t.Fatal("源级显式关闭粘性时不应拦")
	}
	// 全局开启、源跟随 → 拦
	if !globalOn.NeedSessionIDForSource(map[string]any{"session_affinity": -1}, dsh, empty, key) {
		t.Fatal("源跟随全局且全局开启时应拦")
	}
}
