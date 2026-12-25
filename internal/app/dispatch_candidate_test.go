// 调度候选构建与排除原因测试（离线纯函数，不连 DB/Redis）。
package app

import (
	"strings"
	"testing"
	"time"
)

// fixedTestNow 固定测试时间（避免过期判定依赖真实时钟）。
func fixedTestNow() time.Time {
	return time.Date(2026, 12, 25, 0, 0, 0, 0, time.UTC)
}

func dispatchTestSource(id int, extra map[string]any) map[string]any {
	src := map[string]any{
		"id": id, "status": 1, "tier": 0, "models": `["m"]`,
		"protocol": "openai", "provider_id": 1,
	}
	for k, v := range extra {
		src[k] = v
	}
	return src
}

func dispatchTestAccount(id int, extra map[string]any) map[string]any {
	acc := map[string]any{"id": id, "enabled": 1}
	for k, v := range extra {
		acc[k] = v
	}
	return acc
}

func dispatchTestCtx(req DispatchRequest, sources []map[string]any, accounts map[int][]map[string]any) *DispatchContext {
	if req.PublicModel == "" {
		req.PublicModel = "m"
	}
	return &DispatchContext{
		App: noSettingsApp(), Req: req, Config: StrategyConfig{Primary: "none"},
		Sources: sources, Accounts: accounts,
		Hooks: &DispatchHooks{CircuitAllow: func(string, int) bool { return true }},
	}
}

func hasExcluded(ex []DispatchExcluded, scope string, id int, reason string) bool {
	for _, e := range ex {
		if e.Scope == scope && e.ID == id && e.Reason == reason {
			return true
		}
	}
	return false
}

func intCtx(v int) *int { return &v }

func TestDispatchCandidateChannelExclusions(t *testing.T) {
	cases := []struct {
		name   string
		src    map[string]any
		req    DispatchRequest
		hooks  *DispatchHooks
		reason string
	}{
		{"disabled", dispatchTestSource(1, map[string]any{"status": 0}), DispatchRequest{}, nil, "disabled"},
		{"excluded", dispatchTestSource(1, nil), DispatchRequest{ExcludeIDs: []int{1}}, nil, "excluded"},
		{"tier_denied", dispatchTestSource(1, nil), DispatchRequest{TierHint: intCtx(2)}, nil, "tier_denied"},
		{"unsupported_model", dispatchTestSource(1, map[string]any{"models": `["other"]`}), DispatchRequest{}, nil, "unsupported_model"},
		{"unsupported_protocol", dispatchTestSource(1, map[string]any{"protocol": "kiro"}), DispatchRequest{}, nil, "unsupported_protocol"},
		{"rate_limited", dispatchTestSource(1, nil), DispatchRequest{}, &DispatchHooks{
			SourceRateLimited: func(int, string) bool { return true },
		}, "rate_limited"},
		{"source_cooldown", dispatchTestSource(1, nil), DispatchRequest{}, &DispatchHooks{
			SourceCooldown: func(int) bool { return true },
		}, "cooldown"},
		{"provider_circuit", dispatchTestSource(1, nil), DispatchRequest{}, &DispatchHooks{
			CircuitAllow: func(scope string, _ int) bool { return scope != "provider" },
		}, "circuit_open"},
		{"channel_circuit", dispatchTestSource(1, nil), DispatchRequest{}, &DispatchHooks{
			CircuitAllow: func(scope string, _ int) bool { return scope != "channel" },
		}, "circuit_open"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			ctx := dispatchTestCtx(c.req, []map[string]any{c.src},
				map[int][]map[string]any{1: {dispatchTestAccount(11, nil)}})
			if c.hooks != nil {
				if ctx.Hooks != nil && c.name == "provider_circuit" || c.name == "channel_circuit" {
					ctx.Hooks.CircuitAllow = c.hooks.CircuitAllow
				} else {
					ctx.Hooks = c.hooks
				}
			}
			dec := ctx.App.dispatchWithContext(ctx)
			if len(dec.Candidates) != 0 || dec.Chosen != nil {
				t.Fatalf("应无候选，实际 %+v", dec.Candidates)
			}
			if !hasExcluded(dec.Excluded, "channel", 1, c.reason) {
				t.Fatalf("缺少排除原因 %s：%+v", c.reason, dec.Excluded)
			}
			if !strings.HasPrefix(dec.Reason, "no_candidate:") {
				t.Fatalf("空候选应聚合原因：%s", dec.Reason)
			}
		})
	}
}

func TestDispatchCandidateAccountExclusions(t *testing.T) {
	past := "2000-01-01 00:00:00"
	cases := []struct {
		name   string
		acc    map[string]any
		hooks  *DispatchHooks
		reason string
	}{
		{"disabled", dispatchTestAccount(11, map[string]any{"enabled": 0}), nil, "disabled"},
		{"expired", dispatchTestAccount(11, map[string]any{"expires_at": past}), nil, "expired"},
		{"degraded", dispatchTestAccount(11, map[string]any{"consecutive_fail": SourceKeyMaxFail}), nil, "degraded"},
		{"key_cooldown", dispatchTestAccount(11, nil), &DispatchHooks{KeyCooldown: func(int) bool { return true }}, "cooldown"},
		{"quota", dispatchTestAccount(11, nil), &DispatchHooks{QuotaCooldown: func(map[string]any, map[string]any) bool { return true }}, "cooldown"},
		{"credit", dispatchTestAccount(11, nil), &DispatchHooks{CreditExhausted: func(map[string]any, map[string]any) bool { return true }}, "cooldown"},
		{"circuit", dispatchTestAccount(11, nil), &DispatchHooks{CircuitAllow: func(scope string, _ int) bool { return scope != "account" }}, "circuit_open"},
		{"concurrency", dispatchTestAccount(11, map[string]any{"max_concurrency": 2}), &DispatchHooks{AccountConcurrency: func(int) int { return 2 }}, "concurrency_limit"},
		{"rpm", dispatchTestAccount(11, map[string]any{"rpm_limit": 5}), &DispatchHooks{AccountRPMExceeded: func(int, *int) bool { return true }}, "rpm_limit"},
		{"tpm", dispatchTestAccount(11, map[string]any{"tpm_limit": 100}), &DispatchHooks{AccountTPMAllowed: func(int, *int) bool { return false }}, "tpm_limit"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			ctx := dispatchTestCtx(DispatchRequest{}, []map[string]any{dispatchTestSource(1, nil)},
				map[int][]map[string]any{1: {c.acc}})
			if c.hooks != nil {
				if ctx.Hooks != nil && c.name == "circuit" {
					ctx.Hooks.CircuitAllow = c.hooks.CircuitAllow
				} else {
					ctx.Hooks = c.hooks
				}
			}
			dec := ctx.App.dispatchWithContext(ctx)
			if len(dec.Candidates) != 0 || dec.Chosen != nil {
				t.Fatalf("应无候选，实际 %+v", dec.Candidates)
			}
			if !hasExcluded(dec.Excluded, "account", 11, c.reason) {
				t.Fatalf("缺少账号排除原因 %s：%+v", c.reason, dec.Excluded)
			}
			if !hasExcluded(dec.Excluded, "channel", 1, "no_capacity") {
				t.Fatalf("渠道应记 no_capacity：%+v", dec.Excluded)
			}
		})
	}
}

func TestDispatchCandidateVisionFilter(t *testing.T) {
	// 显式视觉列表不含该模型 → 排除；含该模型 → 保留；无视觉字段 → 未知放行
	cases := []struct {
		name   string
		models string
		has    bool
	}{
		{"explicit_no", `["other"]`, false},
		{"explicit_yes", `["m"]`, true},
		{"wildcard", `["*"]`, true},
		{"unknown", ``, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			src := dispatchTestSource(1, nil)
			if c.models != "" {
				src["vision_models"] = c.models
			}
			ctx := dispatchTestCtx(DispatchRequest{HasVision: true}, []map[string]any{src},
				map[int][]map[string]any{1: {dispatchTestAccount(11, nil)}})
			dec := ctx.App.dispatchWithContext(ctx)
			if c.has {
				if len(dec.Candidates) != 1 {
					t.Fatalf("应保留视觉候选，实际 %+v ex=%+v", dec.Candidates, dec.Excluded)
				}
			} else {
				if len(dec.Candidates) != 0 || !hasExcluded(dec.Excluded, "channel", 1, "vision_unsupported") {
					t.Fatalf("应因视觉不支持排除：%+v ex=%+v", dec.Candidates, dec.Excluded)
				}
			}
		})
	}
}

func TestDispatchCandidateChannelConcurrencyAndNoCapacity(t *testing.T) {
	ctx := dispatchTestCtx(DispatchRequest{}, []map[string]any{dispatchTestSource(1, map[string]any{"max_conns": 3})},
		map[int][]map[string]any{1: {dispatchTestAccount(11, nil)}})
	ctx.Hooks.ChannelConcurrencyOK = func(int, int) bool { return false }
	dec := ctx.App.dispatchWithContext(ctx)
	if len(dec.Candidates) != 0 || !hasExcluded(dec.Excluded, "channel", 1, "concurrency_limit") {
		t.Fatalf("渠道并发达限应排除：%+v ex=%+v", dec.Candidates, dec.Excluded)
	}
	// 账下无可用账号：显式注入空账号 → no_capacity
	ctx2 := dispatchTestCtx(DispatchRequest{}, []map[string]any{dispatchTestSource(1, nil)},
		map[int][]map[string]any{1: {}})
	dec2 := ctx2.App.dispatchWithContext(ctx2)
	if len(dec2.Candidates) != 0 || !hasExcluded(dec2.Excluded, "channel", 1, "no_capacity") {
		t.Fatalf("空账号应 no_capacity：%+v ex=%+v", dec2.Candidates, dec2.Excluded)
	}
}

func TestDispatchCandidateLegacyAPIKeyChannel(t *testing.T) {
	// 老库渠道没有 source_keys 行（Accounts=nil 且 App 无 DB）：保留渠道级候选（AccountID=0）
	ctx := &DispatchContext{
		App: noSettingsApp(), Req: DispatchRequest{PublicModel: "m"},
		Config:  StrategyConfig{Primary: "none"},
		Sources: []map[string]any{dispatchTestSource(1, nil)},
		Hooks:   &DispatchHooks{CircuitAllow: func(string, int) bool { return true }},
	}
	dec := ctx.App.dispatchWithContext(ctx)
	if len(dec.Candidates) != 1 || dec.Candidates[0].AccountID != 0 || dec.Chosen == nil || dec.Chosen.ChannelID != 1 {
		t.Fatalf("渠道级兜底候选缺失：%+v", dec)
	}
}

func TestDispatchEmptyCandidateAggregatesReasons(t *testing.T) {
	ex := []DispatchExcluded{
		{Scope: "channel", ID: 1, Reason: "cooldown"},
		{Scope: "channel", ID: 2, Reason: "cooldown"},
		{Scope: "account", ID: 3, Reason: "circuit_open"},
	}
	got := AggregateExcludedReasons(ex)
	if got != "cooldown×2,circuit_open×1" {
		t.Fatalf("聚合原因错误：%s", got)
	}
	if AggregateExcludedReasons(nil) != "unknown" {
		t.Fatal("空排除列表应返回 unknown")
	}
}
