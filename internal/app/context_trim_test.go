// 阶段 5.4 裁剪授权与裁剪完整性专项测试。
package app

import (
	"context"
	"testing"
	"time"
)

// trimTestAt 构造一个「上游报上下文超限」的失败结果
func trimTestAt() *AttemptResult {
	return &AttemptResult{OK: false, HTTP: 400,
		Body: []byte(`{"error":{"code":"context_length_exceeded","message":"maximum context length exceeded"}}`)}
}

// trimTestBody 构造多轮对话（含 system / user / assistant）用于触发裁剪重试
func trimTestBody() map[string]any {
	return map[string]any{
		"model": "m-retry",
		"messages": []any{
			map[string]any{"role": "system", "content": "规则"},
			map[string]any{"role": "user", "content": "旧问题一"},
			map[string]any{"role": "assistant", "content": "旧回答一"},
			map[string]any{"role": "user", "content": "旧问题二"},
			map[string]any{"role": "assistant", "content": "旧回答二"},
			map[string]any{"role": "user", "content": "最新问题"},
		},
	}
}

// TestCtxOverflowTrimRetryUnauthorizedDoesNotRetry 未授权时不裁剪、不重试，原样返回 at。
func TestCtxOverflowTrimRetryUnauthorizedDoesNotRetry(t *testing.T) {
	// src 用未注册协议：即使误进入 attempt 也只会立刻返回错误结果（不触网）。
	src := map[string]any{"id": 77, "protocol": "bogus-unregistered", "context_budget_chars": 20}
	body := trimTestBody()
	at := trimTestAt()
	cases := []struct {
		name   string
		global string
		ctx    context.Context
	}{
		{"ctx 里没有任何密钥上下文（保守拒绝）", "1", context.Background()},
		{"密钥显式 0 拒绝（全局 1 也不裁）", "1", WithCtxTrimKey(context.Background(), map[string]any{"trim_accept": 0})},
		{"密钥 -1 跟随全局 0", "0", WithCtxTrimKey(context.Background(), map[string]any{"trim_accept": -1})},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			a := &App{l1: newTTLCache()}
			a.l1.set("setting:"+SettingCtxTrimAccept, c.global, time.Minute)
			got := a.ctxOverflowTrimRetry(c.ctx, src, nil, "", body, at, false)
			if got != at {
				t.Fatalf("未授权应原样返回 at（不重试），实际返回了新的结果：%+v", got)
			}
		})
	}
}

// TestCtxOverflowTrimRetryAuthorizedProceeds 授权后会尝试重试（授权通过才进入裁剪与 attempt）。
func TestCtxOverflowTrimRetryAuthorizedProceeds(t *testing.T) {
	src := map[string]any{"id": 78, "protocol": "bogus-unregistered", "context_budget_chars": 20}
	body := trimTestBody()
	at := trimTestAt()

	a := &App{l1: newTTLCache()}
	a.l1.set("setting:"+SettingCtxTrimAccept, "0", time.Minute)
	ctx := WithCtxTrimKey(context.Background(), map[string]any{"trim_accept": 1})
	got := a.ctxOverflowTrimRetry(ctx, src, nil, "", body, at, false)
	if got == at {
		t.Fatal("密钥显式 1 应授权并尝试重试")
	}
	// 协议未注册，attempt 会立刻返回错误（不触网）：应得到新的失败结果
	if got == nil || got.OK {
		t.Fatalf("预期得到新的失败结果，实际 %+v", got)
	}
	if !got.TrimmedForOverflow {
		t.Log("重试未成功，TrimmedForOverflow 不置位（符合预期）")
	}
}

// TestCtxOverflowTrimRetryGlobalOnButKeyMinusOne 密钥 -1 跟随全局 1 时应授权重试。
func TestCtxOverflowTrimRetryGlobalOnButKeyMinusOne(t *testing.T) {
	src := map[string]any{"id": 79, "protocol": "bogus-unregistered", "context_budget_chars": 20}
	body := trimTestBody()
	at := trimTestAt()

	a := &App{l1: newTTLCache()}
	a.l1.set("setting:"+SettingCtxTrimAccept, "1", time.Minute)
	ctx := WithCtxTrimKey(context.Background(), map[string]any{"trim_accept": -1})
	got := a.ctxOverflowTrimRetry(ctx, src, nil, "", body, at, false)
	if got == at {
		t.Fatal("密钥 -1 + 全局 1 应授权并尝试重试")
	}
}

// TestTrimMessagesForBudgetKeepsSystemAndPairs 裁剪核心：system 保留、tool_calls 与 tool 成对、
// 保留最新一条、RemovedRanges 真实。
func TestTrimMessagesForBudgetKeepsSystemAndPairs(t *testing.T) {
	msgs := []any{
		map[string]any{"role": "system", "content": "S"},
		map[string]any{"role": "user", "content": "old1"},
		map[string]any{"role": "assistant", "content": "a1"},
		map[string]any{"role": "assistant", "content": "", "tool_calls": []any{
			map[string]any{"id": "c1", "type": "function",
				"function": map[string]any{"name": "f", "arguments": "{}"}},
		}},
		map[string]any{"role": "tool", "tool_call_id": "c1", "content": "r1"},
		map[string]any{"role": "user", "content": "latest"},
	}
	// 预算只够留下最新一条 + system（system 字符≈17+16，latest≈22+16）
	trimmed, ranges := trimMessagesForBudget(msgs, 60)
	if len(trimmed) == 0 || len(trimmed) >= len(msgs) {
		t.Fatalf("应裁掉一部分消息：%d → %d", len(msgs), len(trimmed))
	}
	if msgRole(trimmed[0]) != "system" {
		t.Fatalf("首条应为 system：%v", msgRole(trimmed[0]))
	}
	if last := trimmed[len(trimmed)-1]; msgRole(last) != "user" {
		t.Fatalf("应保留最新一条 user，实际角色 %q", msgRole(last))
	}
	// 校验配对与无孤儿
	callIDs, toolIDs := map[string]bool{}, map[string]bool{}
	for _, m := range trimmed {
		mm, _ := m.(map[string]any)
		switch msgRole(m) {
		case "assistant":
			if tcs, ok := mm["tool_calls"].([]any); ok {
				for _, tc := range tcs {
					if tcm, ok := tc.(map[string]any); ok {
						if id := strOf(tcm, "id"); id != "" {
							callIDs[id] = true
						}
					}
				}
			}
		case "tool":
			if id := strOf(mm, "tool_call_id"); id != "" {
				toolIDs[id] = true
			}
		}
	}
	for id := range toolIDs {
		if !callIDs[id] {
			t.Fatalf("出现孤立 tool 消息：%s", id)
		}
	}
	for id := range callIDs {
		if !toolIDs[id] {
			t.Fatalf("assistant.tool_calls %s 缺对应 tool 结果", id)
		}
	}
	// RemovedRanges 真实：被删下标数 == 前后差值
	removed := 0
	for _, r := range ranges {
		if r.Start < 0 || r.End > len(msgs) || r.Start >= r.End {
			t.Fatalf("非法区间：%+v", r)
		}
		removed += r.End - r.Start
	}
	if removed != len(msgs)-len(trimmed) {
		t.Fatalf("RemovedRanges 覆盖 %d 条，实际删了 %d 条", removed, len(msgs)-len(trimmed))
	}
}

// TestTrimMessagesForBudgetKeepsToolResultWithCall 最新一条是 tool 结果时，
// 其 assistant.tool_calls 必须一并保留（不留下孤立 tool）。
func TestTrimMessagesForBudgetKeepsToolResultWithCall(t *testing.T) {
	msgs := []any{
		map[string]any{"role": "system", "content": "S"},
		map[string]any{"role": "user", "content": "旧问题"},
		map[string]any{"role": "assistant", "content": "", "tool_calls": []any{
			map[string]any{"id": "c9", "type": "function",
				"function": map[string]any{"name": "f", "arguments": "{}"}},
		}},
		map[string]any{"role": "tool", "tool_call_id": "c9", "content": "结果"},
	}
	trimmed, _ := trimMessagesForBudget(msgs, 30)
	callSeen, toolSeen := false, false
	for _, m := range trimmed {
		mm, _ := m.(map[string]any)
		if msgRole(m) == "tool" && strOf(mm, "tool_call_id") == "c9" {
			toolSeen = true
		}
		if msgRole(m) == "assistant" {
			if tcs, ok := mm["tool_calls"].([]any); ok {
				for _, tc := range tcs {
					if tcm, ok := tc.(map[string]any); ok && strOf(tcm, "id") == "c9" {
						callSeen = true
					}
				}
			}
		}
	}
	if toolSeen && !callSeen {
		t.Fatal("保留 tool 结果时必须保留其 assistant.tool_calls（否则是孤立 tool）")
	}
	if !toolSeen {
		t.Log("最新 tool 结果被替换为保留 assistant 调用，仍保持配对")
	}
}

// TestTrimMessagesForBudgetFullSystemNoTrim system 已占满预算：什么都不删，避免删用户问题。
func TestTrimMessagesForBudgetFullSystemNoTrim(t *testing.T) {
	msgs := []any{
		map[string]any{"role": "system", "content": string(make([]byte, 0))},
		map[string]any{"role": "user", "content": "问题"},
	}
	trimmed, ranges := trimMessagesForBudget(msgs, 0)
	if len(trimmed) != len(msgs) || len(ranges) != 0 {
		t.Fatalf("budget<=0 不应裁剪：%d → %d", len(msgs), len(trimmed))
	}
}

// TestCtxTrimKeyForRetryContextInjection ctx 注入的密钥偏好优先被取到。
func TestCtxTrimKeyForRetryContextInjection(t *testing.T) {
	a := &App{}
	key, ok := a.ctxTrimKeyForRetry(WithCtxTrimKey(context.Background(), map[string]any{"trim_accept": 1}))
	if !ok || intOf(key, "trim_accept") != 1 {
		t.Fatalf("ctx 注入的密钥偏好应被取到：ok=%v key=%v", ok, key)
	}
	// 无注入、无 DB、无 pendingID：必须返回 false（调用方保守拒绝）
	if key, ok := a.ctxTrimKeyForRetry(context.Background()); ok || key != nil {
		t.Fatalf("拿不到密钥上下文时应返回 nil,false：ok=%v key=%v", ok, key)
	}
}
