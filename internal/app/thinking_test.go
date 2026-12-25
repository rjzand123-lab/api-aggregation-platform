// 阶段 5 统一思考参数：优先级、能力钳制、预算与 adaptive 的矩阵测试。
package app

import (
	"strings"
	"testing"
)

func knownCaps(protocol string, efforts ...string) ModelCaps {
	return ModelCaps{
		SupportsThinking: true,
		CanDisable:       true,
		Protocol:         protocol,
		Efforts:          efforts,
		Known:            true,
	}
}

// TestParseSpecUserBeatsAdminDefault 用户明确 high 不被管理员默认 low 覆盖
func TestParseSpecUserBeatsAdminDefault(t *testing.T) {
	raw := map[string]any{"reasoning_effort": "high"}
	policy := ThinkingPolicy{DefaultMode: "on", DefaultEffort: "low"}
	spec := ParseThinkingSpec(raw, policy, knownCaps(ProtocolOpenAIReasoningEffort, "low", "medium", "high"))
	if spec.Source != "user" || spec.Effort != "high" || !spec.RequestedByUser {
		t.Fatalf("用户档位必须胜出：%+v", spec)
	}
	if !spec.Applied {
		t.Fatalf("已支持档位应 Applied=true：%+v", spec)
	}
}

// TestParseSpecAdminDefaultWhenUserSilent 用户未表达时采管理员默认
func TestParseSpecAdminDefaultWhenUserSilent(t *testing.T) {
	spec := ParseThinkingSpec(map[string]any{}, ThinkingPolicy{DefaultMode: "on", DefaultEffort: "medium"},
		knownCaps(ProtocolOpenAIReasoningEffort, "low", "medium", "high"))
	if spec.Source != "admin_default" || spec.Mode != "on" || spec.Effort != "medium" {
		t.Fatalf("应采用管理员默认：%+v", spec)
	}
	if spec.RequestedByUser {
		t.Fatalf("用户没提时 RequestedByUser 应为 false")
	}
}

// TestParseSpecPolicyDeny 策略禁止思考覆盖用户但留痕
func TestParseSpecPolicyDeny(t *testing.T) {
	spec := ParseThinkingSpec(map[string]any{"reasoning_effort": "high"},
		ThinkingPolicy{Deny: true}, knownCaps(ProtocolOpenAIReasoningEffort, "high"))
	if spec.Mode != "off" || spec.Applied {
		t.Fatalf("策略禁止时应转为 off 且 Applied=false：%+v", spec)
	}
	if !strings.Contains(spec.DowngradeNote, DowngradePolicyDenied) {
		t.Fatalf("必须记 policy_denied：%q", spec.DowngradeNote)
	}
}

// TestParseSpecEffortClamped 档位不在能力集合 → 映射最近档位并记 effort_clamped
func TestParseSpecEffortClamped(t *testing.T) {
	spec := ParseThinkingSpec(map[string]any{"reasoning_effort": "xhigh"},
		ThinkingPolicy{}, knownCaps(ProtocolOpenAIReasoningEffort, "low", "high"))
	if spec.Effort != "high" {
		t.Fatalf("xhigh 应映射到最近的 high：%q", spec.Effort)
	}
	if !strings.Contains(spec.DowngradeNote, DowngradeEffortClamped) {
		t.Fatalf("必须记 effort_clamped：%q", spec.DowngradeNote)
	}
}

// TestParseSpecBudgetNegativeZero 负预算钳为 0
func TestParseSpecBudgetNegativeZero(t *testing.T) {
	spec := ParseThinkingSpec(map[string]any{"thinking": map[string]any{"type": "enabled", "budget_tokens": -500}},
		ThinkingPolicy{}, knownCaps(ProtocolAnthropicThinkingBudget))
	if spec.BudgetTokens != 0 {
		t.Fatalf("负预算必须钳为 0，得到 %d", spec.BudgetTokens)
	}
}

// TestParseSpecBudgetClamped 预算超 MaxOutputTokens → 钳制并记 budget_clamped
func TestParseSpecBudgetClamped(t *testing.T) {
	caps := knownCaps(ProtocolAnthropicThinkingBudget)
	caps.MaxOutputTokens = 4096
	spec := ParseThinkingSpec(map[string]any{"thinking": map[string]any{"type": "enabled", "budget_tokens": 20000}},
		ThinkingPolicy{}, caps)
	if spec.BudgetTokens != 4096 {
		t.Fatalf("预算应钳到 4096，得到 %d", spec.BudgetTokens)
	}
	if !strings.Contains(spec.DowngradeNote, DowngradeBudgetClamped) {
		t.Fatalf("必须记 budget_clamped：%q", spec.DowngradeNote)
	}
}

// TestParseSpecBudgetZero 预算 0 保持未指定，不凭空造
func TestParseSpecBudgetZero(t *testing.T) {
	spec := ParseThinkingSpec(map[string]any{"thinking": map[string]any{"type": "enabled", "budget_tokens": 0}},
		ThinkingPolicy{}, knownCaps(ProtocolAnthropicThinkingBudget))
	if spec.BudgetTokens != 0 {
		t.Fatalf("预算 0 应保持 0，得到 %d", spec.BudgetTokens)
	}
}

// TestParseSpecAdaptive 不支持 adaptive 时记录降级，不静默生效
func TestParseSpecAdaptive(t *testing.T) {
	spec := ParseThinkingSpec(map[string]any{
		"thinking": map[string]any{"type": "adaptive"},
	}, ThinkingPolicy{}, knownCaps(ProtocolOpenAIReasoningEffort, "medium"))
	if spec.Adaptive {
		t.Fatalf("OpenAI 协议不支持 adaptive，不应生效：%+v", spec)
	}
	if !strings.Contains(spec.DowngradeNote, DowngradeThinkingDrop) {
		t.Fatalf("应记 thinking_drop：%q", spec.DowngradeNote)
	}
	// Gemini 协议支持 adaptive
	spec = ParseThinkingSpec(map[string]any{
		"thinking": map[string]any{"type": "adaptive"},
	}, ThinkingPolicy{}, ModelCaps{SupportsThinking: true, CanDisable: true, Protocol: ProtocolGeminiThinkingConfig, Known: true})
	if !spec.Adaptive {
		t.Fatalf("Gemini 协议应保留 adaptive：%+v", spec)
	}
}

// TestParseSpecUnsupportedPaths 能力不支持的三路径：拒绝 / 降级 / 忽略
func TestParseSpecUnsupportedPaths(t *testing.T) {
	caps := ModelCaps{SupportsThinking: false, Protocol: ProtocolNone, Known: true}
	raw := map[string]any{"reasoning_effort": "high"}

	// 1) 拒绝路径：留 think unsupported 记录，渲染返回 error
	rej := ParseThinkingSpec(raw, ThinkingPolicy{OnUnsupported: UnsupportedReject}, caps)
	if !strings.Contains(rej.DowngradeNote, "拒绝请求") {
		t.Fatalf("拒绝路径应写明拒绝：%+v", rej)
	}
	if _, dg, err := RenderThinking(rej, caps); err == nil || !dg.Active {
		t.Fatalf("拒绝路径必须返回 error 与降级记录：dg=%+v err=%v", dg, err)
	}

	// 2) 降级路径：Applied=false + 降级记录
	dw := ParseThinkingSpec(raw, ThinkingPolicy{OnUnsupported: UnsupportedDowngrade}, caps)
	if dw.Applied || dw.DowngradeNote == "" {
		t.Fatalf("降级路径必须留痕且不应用：%+v", dw)
	}
	if !strings.Contains(dw.DowngradeNote, DowngradeThinkingUnsupported) {
		t.Fatalf("应记 thinking_unsupported：%q", dw.DowngradeNote)
	}

	// 3) 忽略路径：也必须有记录，不得静默丢字段
	ig := ParseThinkingSpec(raw, ThinkingPolicy{OnUnsupported: UnsupportedIgnore}, caps)
	if ig.Applied || ig.DowngradeNote == "" {
		t.Fatalf("忽略路径必须留痕：%+v", ig)
	}
	if !strings.Contains(ig.DowngradeNote, DowngradeThinkingUnsupported) {
		t.Fatalf("应记 thinking_unsupported：%q", ig.DowngradeNote)
	}
}

// TestParseSpecCanDisableFalse 支持思考但关不掉 → 三种路径
func TestParseSpecCanDisableFalse(t *testing.T) {
	caps := ModelCaps{SupportsThinking: true, CanDisable: false, Protocol: ProtocolOpenAIReasoningEffort,
		Efforts: []string{"low", "medium", "high"}, Known: true}
	raw := map[string]any{"reasoning_effort": "none"}

	rej := ParseThinkingSpec(raw, ThinkingPolicy{OnUnsupported: UnsupportedReject}, caps)
	if _, _, err := RenderThinking(rej, caps); err == nil {
		t.Fatalf("默认（convert_only）关不掉应拒绝")
	}

	dw := ParseThinkingSpec(raw, ThinkingPolicy{OnUnsupported: UnsupportedDowngrade}, caps)
	if dw.Mode != "on" || dw.Effort == "" || dw.Applied != true {
		t.Fatalf("降级路径应落到最低档：%+v", dw)
	}
	if !strings.Contains(dw.DowngradeNote, DowngradeThinkingUnsupported) {
		t.Fatalf("应记 thinking_unsupported：%q", dw.DowngradeNote)
	}
}

// TestParseSpecCapUnknown 能力未知时按通用约定并记 cap_unknown
func TestParseSpecCapUnknown(t *testing.T) {
	spec := ParseThinkingSpec(map[string]any{"reasoning_effort": "high"}, ThinkingPolicy{}, ModelCaps{})
	if !spec.Applied || !strings.Contains(spec.DowngradeNote, DowngradeCapUnknown) {
		t.Fatalf("能力未知应 Applied 且记 cap_unknown：%+v", spec)
	}
}

// TestCanonEffortsFromMeta 能力表缺行时回退 effort_json，输出顺序与契约一致
func TestCanonEffortsFromMeta(t *testing.T) {
	m := &ModelMeta{EffortJSON: `{"options":["light","xhigh"],"by_function":{"chat":{"support_thinking":true,"options":["high","low"]}}}`}
	got := canonEffortsFromMeta(m)
	want := []string{"low", "xhigh", "high"}
	if len(got) != len(want) {
		t.Fatalf("档位并集不符：%v，期望 %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("顺序必须保持首次出现：%v，期望 %v", got, want)
		}
	}
	if canonEffortsFromMeta(nil) != nil || canonEffortsFromMeta(&ModelMeta{EffortJSON: "bad"}) != nil {
		t.Fatalf("空/坏 JSON 应返回 nil 且不 panic")
	}
	// 能力表读取在 DB 未接时静默返回 nil，不 panic
	a := &App{}
	if a.modelCapabilitiesAll() != nil {
		t.Fatalf("无 DB 时能力表应返回 nil")
	}
}
