// 反代渠道（workbuddy 等）的思考档位落地回归测试。
//
// 线上实测（2026-12-15，source_id=79 workbuddy / deepseek-v4-flash）：
// 客户端选低档，request_logs.parameter_profile 却记成 effort:high，
// 单步耗时 4~13 秒。这条链路走 applyRelayThinking → applyRelayThinkTier，
// 若 intent.Effort 为空，relayThinkEffort 会兜底成 high（relay_think_tier.go:22）。
package app

import "testing"

var ensureCompat = ClientKeyCompat{Mode: CompatEnsure, Fields: map[string]CompatPolicy{}}

// 修复后：客户端要 low，workbuddy 上游只认开关，low 应发 thinking.type:disabled
func TestRelayTierKeepsClientLow(t *testing.T) {
	a := &App{}
	src := map[string]any{"id": 0, "protocol": "workbuddy"}
	body := map[string]any{
		"thinking":         map[string]any{"type": "enabled"},
		"reasoning_effort": "low",
	}
	out := a.applyRelayThinking(copyMap(body), src, "deepseek-v4-flash",
		ParseClientIntent(body), ensureCompat)
	if got := out["reasoning_effort"]; got != nil {
		t.Fatalf("low 档不应保留 reasoning_effort（上游只认开关），实际 %v（整包 %v）", got, out)
	}
	th, _ := out["thinking"].(map[string]any)
	if th == nil || th["type"] != "disabled" {
		t.Fatalf("low 档应发 thinking.type=disabled，实际 %v", th)
	}
}

// 客户端未表达强度时，兜底 high 的行为要保留（「我要它想」的语义）
func TestRelayTierFallbackHighWhenUnspecified(t *testing.T) {
	a := &App{}
	src := map[string]any{"id": 0, "protocol": "workbuddy"}
	body := map[string]any{"thinking": map[string]any{"type": "enabled"}}
	out := a.applyRelayThinking(copyMap(body), src, "deepseek-v4-flash",
		ParseClientIntent(body), ensureCompat)
	if got := out["reasoning_effort"]; got != "high" {
		t.Fatalf("未指定强度时应兜底 high，实际 %v", got)
	}
}
