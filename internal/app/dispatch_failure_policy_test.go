// 失败策略表测试：十类错误 × 动作逐项断言 + 错误归类 + 流式已输出不换账号。
package app

import "testing"

func TestFailurePolicyTable(t *testing.T) {
	want := map[string]FailurePolicy{
		FailureConnect: {
			Kind: FailureConnect, Retry: true, SwitchAccount: true, SwitchChannel: true, SwitchProvider: true,
			CircuitCount: true, CircuitScope: "channel", Cooldown: CooldownNone, Alert: AlertAccumulate,
		},
		FailureAuth: {
			Kind: FailureAuth, SwitchAccount: true, SwitchChannel: true, SwitchProvider: true,
			CircuitCount: true, CircuitScope: "channel", Cooldown: CooldownSourceLong, Alert: AlertYes,
		},
		FailureAccountExpired: {
			Kind: FailureAccountExpired, SwitchAccount: true, SwitchChannel: true,
			Cooldown: CooldownMarkExpired, Alert: AlertAccumulate,
		},
		FailureRateLimit: {
			Kind: FailureRateLimit, Retry: true, SwitchAccount: true, SwitchChannel: true,
			CircuitCount: true, CircuitScope: "account", Cooldown: CooldownKey, Alert: AlertNone,
		},
		FailureQuota: {
			Kind: FailureQuota, SwitchAccount: true, SwitchChannel: true,
			Cooldown: CooldownQuota, Alert: AlertAccumulate,
		},
		FailureServer: {
			Kind: FailureServer, Retry: true, SwitchAccount: true, SwitchChannel: true, SwitchProvider: true,
			CircuitCount: true, CircuitScope: "channel", Cooldown: CooldownSourceBackoff, Alert: AlertAccumulate,
		},
		FailureTimeout: {
			Kind: FailureTimeout, Retry: true, SwitchAccount: true, SwitchChannel: true, SwitchProvider: true,
			CircuitCount: true, CircuitScope: "channel", Cooldown: CooldownNone, Alert: AlertAccumulate,
		},
		FailureStreamInterrupted: {
			Kind: FailureStreamInterrupted, CircuitCount: true, CircuitScope: "channel",
			Bill: true, Cooldown: CooldownNone, Alert: AlertAccumulate,
		},
		FailureClientReject: {
			Kind: FailureClientReject, Cooldown: CooldownNone, Alert: AlertNone,
		},
		FailureBadResponse: {
			Kind: FailureBadResponse, SwitchAccount: true, SwitchChannel: true,
			CircuitCount: true, CircuitScope: "channel", Cooldown: CooldownNone, Alert: AlertYes,
		},
	}
	for kind, w := range want {
		got := FailurePolicyFor(kind)
		if got != w {
			t.Fatalf("策略表 %s 不符：\n got=%+v\nwant=%+v", kind, got, w)
		}
	}
	if len(want) != 10 {
		t.Fatalf("应覆盖十类错误，实际 %d", len(want))
	}
}

func TestFailurePolicyUnknownConservative(t *testing.T) {
	for _, kind := range []string{"", "nonsense", FailureUnknown} {
		p := FailurePolicyFor(kind)
		if p.Kind != FailureUnknown || p.Retry || p.SwitchAccount || p.SwitchChannel || p.SwitchProvider ||
			p.CircuitCount || p.Bill || p.Cooldown != CooldownNone || p.Alert != AlertNone {
			t.Fatalf("未知类别应保守：%q → %+v", kind, p)
		}
	}
}

func TestFailureStreamedNoSwitch(t *testing.T) {
	p := FailurePolicyFor(FailureStreamInterrupted)
	if p.SwitchAccount || p.SwitchChannel || p.SwitchProvider || p.Retry {
		t.Fatalf("流式已输出禁止换账号/渠道/供应商/重试：%+v", p)
	}
	if !p.CircuitCount || !p.Bill {
		t.Fatalf("流式中断仍应熔断计数并按已产生用量计费：%+v", p)
	}
	if FailureSwitchAllowed(p, false) {
		t.Fatal("流式中断策略本身不应允许切换")
	}
	// 已输出后即使策略允许切换也必须禁止
	if FailureSwitchAllowed(FailurePolicyFor(FailureServer), true) {
		t.Fatal("流式已输出后禁止任何切换/重试（计划书 :1424）")
	}
	if !FailureSwitchAllowed(FailurePolicyFor(FailureServer), false) {
		t.Fatal("未输出时 5xx 应允许切换")
	}
	if FailureSwitchAllowed(FailurePolicyFor(FailureClientReject), false) {
		t.Fatal("400 参数错误不应切换")
	}
}

func TestClassifyDispatchFailure(t *testing.T) {
	app := noSettingsApp()
	past := "2000-01-01 00:00:00"
	cases := []struct {
		name     string
		src      map[string]any
		sk       map[string]any
		at       *AttemptResult
		streamed bool
		want     string
	}{
		{"nil", nil, nil, nil, false, FailureUnknown},
		{"streamed", nil, nil, &AttemptResult{HTTP: 500}, true, FailureStreamInterrupted},
		{"at_streamed", nil, nil, &AttemptResult{HTTP: 500, Streamed: true}, false, FailureStreamInterrupted},
		{"risk_blocked", nil, nil, &AttemptResult{HTTP: 451, RiskBlocked: true}, false, FailureClientReject},
		{"expired", nil, dispatchTestAccount(1, map[string]any{"expires_at": past}), &AttemptResult{HTTP: 401}, false, FailureAccountExpired},
		{"connect", nil, nil, &AttemptResult{HTTP: 0, Error: "connection refused"}, false, FailureConnect},
		{"timeout", nil, nil, &AttemptResult{HTTP: 0, NoResponseTimeout: true}, false, FailureTimeout},
		{"timeout_text", nil, nil, &AttemptResult{HTTP: 0, Error: "context deadline exceeded"}, false, FailureTimeout},
		{"server", nil, nil, &AttemptResult{HTTP: 502}, false, FailureServer},
		{"auth401", nil, nil, &AttemptResult{HTTP: 401}, false, FailureAuth},
		{"auth403", nil, nil, &AttemptResult{HTTP: 403}, false, FailureAuth},
		{"client400", nil, nil, &AttemptResult{HTTP: 400}, false, FailureClientReject},
		{"client422", nil, nil, &AttemptResult{HTTP: 422}, false, FailureClientReject},
		{"rate429", nil, nil, &AttemptResult{HTTP: 429}, false, FailureRateLimit},
		{"quota402", nil, nil, &AttemptResult{HTTP: 402}, false, FailureQuota},
		{"quota_flag", nil, nil, &AttemptResult{HTTP: 500, QuotaExhausted: true}, false, FailureQuota},
		{"bad_response", nil, nil, &AttemptResult{HTTP: 200, NoContent: true}, false, FailureBadResponse},
		{"not_found", nil, nil, &AttemptResult{HTTP: 404}, false, FailureServer},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := app.classifyDispatchFailure(c.src, c.sk, c.at, c.streamed); got != c.want {
				t.Fatalf("归类错误：got %s want %s", got, c.want)
			}
		})
	}
}
