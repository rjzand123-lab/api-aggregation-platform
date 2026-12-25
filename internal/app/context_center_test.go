// 阶段 5.3 / 5.4 预算分解与统一授权专项测试。
package app

import (
	"strings"
	"testing"
	"time"
)

// capTestApp 构造只带 L1 缓存的最小 App（不接 DB），并注入一个「源+模型」的能力。
//
// 能力走 mcCacheSetCap 注入（与线上生效能力同一缓存路径），ModelCapIntFor 能读到，
// 不依赖数据库。
func capTestApp(t *testing.T, srcID int, model string, cap ModelCapability) *App {
	t.Helper()
	a := &App{l1: newTTLCache()}
	mcCacheSetCap(a, srcID, model, capCacheEntry{Found: true, Cap: &cap})
	return a
}

func capWindow(v int) *int { return &v }

// TestComputeContextBudgetSplitsWindowAndInputLimit 窗口与输入限制必须分开记录。
func TestComputeContextBudgetSplitsWindowAndInputLimit(t *testing.T) {
	model := "m-split"
	win := 1000
	in := 500
	maxOut := 100
	a := capTestApp(t, 7, model, ModelCapability{
		ContextWindow: &win, MaxInputTokens: &in, MaxOutputTokens: &maxOut,
	})
	src := map[string]any{"id": 7, "models": `["` + model + `"]`}
	b := a.computeContextBudget(src, model, map[string]any{}, CtxTransparent)

	if b.Window != 1000 {
		t.Fatalf("Window 应为 1000，实际 %d", b.Window)
	}
	if b.InputLimit != 500 || b.InputLimit == b.Window {
		t.Fatalf("InputLimit 应取 max_input_tokens=500 且 != Window，实际 %d (Window=%d)", b.InputLimit, b.Window)
	}
	if b.OutputLimit != 100 {
		t.Fatalf("OutputLimit 应为 100，实际 %d", b.OutputLimit)
	}
	if b.SafetyMargin != 50 { // floor(1000*0.05)
		t.Fatalf("SafetyMargin 应为 50，实际 %d", b.SafetyMargin)
	}
	// Available = min(base=window, inputLimit=500) - out100 - thinking0 - floor(base*0.05)=50 = 350
	if b.Available != 350 {
		t.Fatalf("Available 应为 350，实际 %d", b.Available)
	}
	if b.Strategy != "reject" || b.Chosen != b.Available {
		t.Fatalf("默认策略应为 reject 且 Chosen=Available：%+v", b)
	}
	if b.Incomplete != "" {
		t.Fatalf("能力齐全不该有 Incomplete：%q", b.Incomplete)
	}
}

// TestComputeContextBudgetInputFallbackToWindow 读不到 max_input_tokens 时退回窗口，
// 但必须记 Incomplete 标记，且窗口/输入限制仍分开记录。
func TestComputeContextBudgetInputFallbackToWindow(t *testing.T) {
	model := "m-win"
	win := 1000
	a := capTestApp(t, 8, model, ModelCapability{ContextWindow: &win})
	src := map[string]any{"id": 8, "models": `["` + model + `"]`}
	b := a.computeContextBudget(src, model, map[string]any{"max_tokens": 200}, CtxTransparent)

	if b.Window != 1000 || b.InputLimit != 1000 {
		t.Fatalf("Window/InputLimit 应为 1000/1000：%+v", b)
	}
	if !strings.Contains(b.Incomplete, ctxBudgetInputFallback) {
		t.Fatalf("缺 max_input_tokens 应记 %s，实际 %q", ctxBudgetInputFallback, b.Incomplete)
	}
	if b.OutputLimit != 200 {
		t.Fatalf("OutputLimit 应取客户端 200，实际 %d", b.OutputLimit)
	}
	// Available = 1000 - 200 - floor(1000*0.05)=50 = 750
	if b.Available != 750 {
		t.Fatalf("Available 应为 750，实际 %d", b.Available)
	}
}

// TestComputeContextBudgetUnknownCapability DB=nil 且无能力：不 panic、记 Incomplete。
func TestComputeContextBudgetUnknownCapability(t *testing.T) {
	a := &App{} // DB=nil，l1=nil
	src := map[string]any{"id": 9, "models": `["m-unknown"]`}
	b := a.computeContextBudget(src, "m-unknown", map[string]any{"messages": []any{}}, CtxTransparent)

	if b.Window != 0 || b.InputLimit != 0 {
		t.Fatalf("能力未知时 Window/InputLimit 应为 0：%+v", b)
	}
	if !strings.Contains(b.Incomplete, CtxBudgetIncomplete) {
		t.Fatalf("应记 %s，实际 %q", CtxBudgetIncomplete, b.Incomplete)
	}
	if b.Available != 0 {
		t.Fatalf("未知时保守可用预算为 0，实际 %d", b.Available)
	}
}

// TestComputeContextBudgetThinkingAndProtectMode 思考预算扣减与保护模式基数。
func TestComputeContextBudgetThinkingAndProtectMode(t *testing.T) {
	model := "m-think"
	win := 1000
	maxOut := 100
	a := capTestApp(t, 10, model, ModelCapability{ContextWindow: &win, MaxOutputTokens: &maxOut})
	src := map[string]any{"id": 10, "models": `["` + model + `"]`}
	body := map[string]any{"thinking": map[string]any{"budget_tokens": 300}}

	// 透明模式：Available = 1000 - 100 - 300 - 50 = 550
	b := a.computeContextBudget(src, model, body, CtxTransparent)
	if b.ThinkingBudget != 300 {
		t.Fatalf("ThinkingBudget 应为 300，实际 %d", b.ThinkingBudget)
	}
	if b.Available != 550 {
		t.Fatalf("Available 应为 550，实际 %d", b.Available)
	}

	// 保护模式：基数 floor(1000*0.6)=600，余量 floor(600*0.05)=30；
	// Available = min(600,1000) - 100 - 300 - 30 = 170
	bp := a.computeContextBudget(src, model, body, CtxProtect)
	if bp.SafetyMargin != 30 {
		t.Fatalf("保护模式 SafetyMargin 应为 30，实际 %d", bp.SafetyMargin)
	}
	if bp.Available != 170 {
		t.Fatalf("保护模式 Available 应为 170，实际 %d", bp.Available)
	}
}

// TestComputeContextBudgetReasoningMaxTokens 读取 reasoning.max_tokens 作为思考预算。
func TestComputeContextBudgetReasoningMaxTokens(t *testing.T) {
	model := "m-reason"
	win := 1000
	maxOut := 100
	a := capTestApp(t, 11, model, ModelCapability{ContextWindow: &win, MaxOutputTokens: &maxOut})
	src := map[string]any{"id": 11, "models": `["` + model + `"]`}
	b := a.computeContextBudget(src, model, map[string]any{
		"reasoning": map[string]any{"max_tokens": 150},
	}, CtxTransparent)
	if b.ThinkingBudget != 150 {
		t.Fatalf("应读到 reasoning.max_tokens=150，实际 %d", b.ThinkingBudget)
	}
	if b.Available != 1000-100-150-50 {
		t.Fatalf("Available 错误：%d", b.Available)
	}
}

// TestCtxTrimAuthorizedMatrix 授权三态矩阵。
func TestCtxTrimAuthorizedMatrix(t *testing.T) {
	cases := []struct {
		name   string
		global string
		key    map[string]any
		want   bool
	}{
		{"key=1 即使全局0也允许", "0", map[string]any{"trim_accept": 1}, true},
		{"key=0 即使全局1也拒绝", "1", map[string]any{"trim_accept": 0}, false},
		{"key=-1 跟随全局1", "1", map[string]any{"trim_accept": -1}, true},
		{"key=-1 跟随全局0", "0", map[string]any{"trim_accept": -1}, false},
		{"缺省跟随全局1", "1", nil, true},
		{"缺省跟随全局0", "0", map[string]any{}, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			a := &App{l1: newTTLCache()}
			a.l1.set("setting:"+SettingCtxTrimAccept, c.global, time.Minute)
			if got := a.CtxTrimAuthorized(c.key); got != c.want {
				t.Fatalf("CtxTrimAuthorized=%v，期望 %v（global=%s key=%v）", got, c.want, c.global, c.key)
			}
			// 旧入口 CtxTrimAllowed 必须与统一入口一致
			if got := a.CtxTrimAllowed(c.key); got != c.want {
				t.Fatalf("CtxTrimAllowed=%v，期望 %v", got, c.want)
			}
		})
	}
}

// TestCtxApplyUnauthorizedRejectsWithKeywords 超限未授权：拒绝文案含 context/limit/estimated。
func TestCtxApplyUnauthorizedRejectsWithKeywords(t *testing.T) {
	model := "m-reject"
	win := 1000
	maxOut := 100
	a := capTestApp(t, 12, model, ModelCapability{ContextWindow: &win, MaxOutputTokens: &maxOut})
	a.l1.set("setting:"+SettingCtxTrimAccept, "0", time.Minute)
	src := map[string]any{"id": 12, "models": `["` + model + `"]`}

	var msgs []any
	msgs = append(msgs, map[string]any{"role": "system", "content": "规则"})
	msgs = append(msgs, map[string]any{"role": "user", "content": strings.Repeat("字", 3000)})
	body := map[string]any{"messages": msgs, "max_tokens": 100}

	res := a.CtxApply(body, src, model, map[string]any{"trim_accept": 0})
	if res.Reject == "" {
		t.Fatal("超限未授权应返回拒绝")
	}
	for _, kw := range []string{"context", "limit", "estimated"} {
		if !strings.Contains(res.Reject, kw) {
			t.Fatalf("拒绝文案缺少关键词 %q：%s", kw, res.Reject)
		}
	}
	if res.TrimApplied || res.TrimInfo != nil {
		t.Fatal("未授权不应发生裁剪")
	}
	if res.Budget == nil || res.Budget.Available != 850 {
		t.Fatalf("拒绝结果应带预算分解：%+v", res.Budget)
	}
}

// TestCtxApplyAuthorizedTrimsAndWritesTrimInfo 授权时裁剪并写 TrimInfo，
// 且不破坏 system 与 tool_calls/tool 配对。
func TestCtxApplyAuthorizedTrimsAndWritesTrimInfo(t *testing.T) {
	model := "m-trim"
	win := 1000
	maxOut := 100
	a := capTestApp(t, 13, model, ModelCapability{ContextWindow: &win, MaxOutputTokens: &maxOut})
	a.l1.set("setting:"+SettingCtxTrimAccept, "1", time.Minute)
	src := map[string]any{"id": 13, "models": `["` + model + `"]`}

	msgs := []any{
		map[string]any{"role": "system", "content": "系统规则"},
		map[string]any{"role": "user", "content": strings.Repeat("旧", 3000)},
		map[string]any{"role": "assistant", "content": "", "tool_calls": []any{
			map[string]any{"id": "call_1", "type": "function",
				"function": map[string]any{"name": "f", "arguments": "{}"}},
		}},
		map[string]any{"role": "tool", "tool_call_id": "call_1", "content": "结果1"},
		map[string]any{"role": "assistant", "content": "", "tool_calls": []any{
			map[string]any{"id": "call_2", "type": "function",
				"function": map[string]any{"name": "g", "arguments": "{}"}},
		}},
		map[string]any{"role": "tool", "tool_call_id": "call_2", "content": "结果2"},
		map[string]any{"role": "user", "content": "现在呢"},
	}
	body := map[string]any{"messages": msgs, "max_tokens": 100}

	res := a.CtxApply(body, src, model, map[string]any{"trim_accept": 1})
	if res.Reject != "" {
		t.Fatalf("授权后不应拒绝：%s", res.Reject)
	}
	if res.TrimInfo == nil {
		t.Fatal("授权裁剪后应写 TrimInfo")
	}
	info := res.TrimInfo
	if !info.Authorized || info.Reason != "overflow" {
		t.Fatalf("TrimInfo 标记错误：%+v", info)
	}
	if info.BeforeMessages != len(msgs) || info.AfterMessages >= info.BeforeMessages {
		t.Fatalf("条数记录错误：before=%d after=%d", info.BeforeMessages, info.AfterMessages)
	}
	if info.BeforeTokens <= info.AfterTokens {
		t.Fatalf("token 估算应下降：%d → %d", info.BeforeTokens, info.AfterTokens)
	}
	if len(info.RemovedRanges) == 0 {
		t.Fatal("RemovedRanges 不应为空")
	}

	// 校验输出消息：system 保留、无孤立 tool、tool_calls 与 tool 成对
	out, _ := res.Body["messages"].([]any)
	if len(out) != info.AfterMessages {
		t.Fatalf("输出条数 %d != TrimInfo.AfterMessages %d", len(out), info.AfterMessages)
	}
	systemSeen := false
	callIDs := map[string]bool{}
	toolIDs := map[string]bool{}
	for _, m := range out {
		mm, _ := m.(map[string]any)
		role, _ := mm["role"].(string)
		if role == "system" {
			systemSeen = true
		}
		if role == "assistant" {
			if tcs, ok := mm["tool_calls"].([]any); ok {
				for _, tc := range tcs {
					tcm, _ := tc.(map[string]any)
					if id := strOf(tcm, "id"); id != "" {
						callIDs[id] = true
					}
				}
			}
		}
		if role == "tool" {
			if id := strOf(mm, "tool_call_id"); id != "" {
				toolIDs[id] = true
			}
		}
	}
	if !systemSeen {
		t.Fatal("裁剪后 system 消息必须保留")
	}
	for id := range toolIDs {
		if !callIDs[id] {
			t.Fatalf("存在孤立 tool 消息：%s", id)
		}
	}
	for id := range callIDs {
		if !toolIDs[id] {
			t.Fatalf("assistant.tool_calls %s 缺少对应 tool 结果", id)
		}
	}

	// RemovedRanges 必须真实：区间内下标在原消息里确实被删，区间外都被保留
	removed := map[int]bool{}
	for _, r := range info.RemovedRanges {
		if r.Start < 0 || r.End > len(msgs) || r.Start >= r.End {
			t.Fatalf("非法区间：%+v（共 %d 条）", r, len(msgs))
		}
		for i := r.Start; i < r.End; i++ {
			removed[i] = true
		}
	}
	if len(out) != len(msgs)-len(removed) {
		t.Fatalf("RemovedRanges 条数 %d 与前后差值 %d 不一致", len(removed), len(msgs)-len(out))
	}
}

// TestCtxApplyShortContextPasses 短上下文不裁剪不拒绝。
func TestCtxApplyShortContextPasses(t *testing.T) {
	model := "m-short"
	win := 200000
	maxOut := 4096
	a := capTestApp(t, 14, model, ModelCapability{ContextWindow: &win, MaxOutputTokens: &maxOut})
	src := map[string]any{"id": 14, "models": `["` + model + `"]`}
	msgs := []any{
		map[string]any{"role": "system", "content": "规则"},
		map[string]any{"role": "user", "content": "你好"},
		map[string]any{"role": "assistant", "content": "你好，有什么可以帮你？"},
		map[string]any{"role": "user", "content": "讲个笑话"},
	}
	body := map[string]any{"messages": msgs, "max_tokens": 100}
	res := a.CtxApply(body, src, model, map[string]any{"trim_accept": 0})
	if res.Reject != "" {
		t.Fatalf("短上下文不应拒绝：%s", res.Reject)
	}
	if res.TrimApplied || res.TrimInfo != nil {
		t.Fatal("短上下文不应裁剪")
	}
	if res.Estimated <= 0 || res.Budget == nil {
		t.Fatalf("应返回估算与预算：%+v", res)
	}
	if len(res.Body["messages"].([]any)) != len(msgs) {
		t.Fatal("短上下文消息不应变化")
	}
}

// TestCtxApplyWindowUnknownPasses 窗口与输入限制都未知时放行。
func TestCtxApplyWindowUnknownPasses(t *testing.T) {
	a := &App{}
	src := map[string]any{"id": 15, "models": `["m-x"]`}
	body := map[string]any{"messages": []any{
		map[string]any{"role": "user", "content": strings.Repeat("字", 10000)},
	}}
	res := a.CtxApply(body, src, "m-x", map[string]any{"trim_accept": 0})
	if res.Reject != "" || res.TrimApplied {
		t.Fatalf("窗口未知应放行，不裁剪不拒绝：%+v", res)
	}
}

// TestCtxTrimBudgetCharsPure 字符预算折算纯函数边界。
func TestCtxTrimBudgetCharsPure(t *testing.T) {
	if got := ctxTrimBudgetChars(0); got != 0 {
		t.Fatalf("0 应返回 0，实际 %d", got)
	}
	if got := ctxTrimBudgetChars(100); got != 150 {
		t.Fatalf("100 应折算为 150，实际 %d", got)
	}
}
