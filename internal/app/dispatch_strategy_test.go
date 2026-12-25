// 策略注册表、固定优先级、启停规则与手动覆盖规则测试（离线）。
package app

import (
	"math/rand"
	"testing"
)

func TestDispatchStrategyOrdersFixed(t *testing.T) {
	want := []struct {
		name  string
		order int
	}{
		{StrategyCapability, 10},
		{StrategyManual, 20},
		{StrategySession, 30},
		{StrategyTier, 40},
		{StrategyHealth, 50},
		{StrategyConcurrency, 60},
		{StrategyRate, 70},
		{StrategyCost, 80},
		{StrategyWeighted, 90},
		{StrategyRoundRobin, 100},
		{StrategyLeastConcurrency, 110},
		{StrategyLowestLatency, 120},
		{StrategySuccessRate, 130},
	}
	list := DispatchStrategies()
	if len(list) != len(want) {
		t.Fatalf("内建策略数量错误：got %d want %d", len(list), len(want))
	}
	for i, w := range want {
		if list[i].Name() != w.name || list[i].Order() != w.order {
			t.Fatalf("第 %d 位策略应为 %s/%d，实际 %s/%d", i, w.name, w.order, list[i].Name(), list[i].Order())
		}
		if i > 0 && list[i-1].Order() >= list[i].Order() {
			t.Fatalf("策略未按 Order 升序：%s/%d 在 %s/%d 之后", list[i-1].Name(), list[i-1].Order(), list[i].Name(), list[i].Order())
		}
	}
	if DispatchStrategyNames()[0] != StrategyCapability {
		t.Fatal("可查询策略名顺序错误")
	}
}

func TestDispatchRegistryRegisterAndSort(t *testing.T) {
	custom := &dispatchStrategy{
		name: "zz_test_custom", order: 999,
		apply: func(_ *DispatchContext, cands []DispatchCandidate) []DispatchCandidate { return cands },
	}
	RegisterDispatchStrategy(custom)
	defer func() {
		dispatchStrategyMu.Lock()
		delete(dispatchStrategyReg, custom.name)
		dispatchStrategyMu.Unlock()
	}()
	list := DispatchStrategies()
	if len(list) != 14 || list[len(list)-1].Name() != "zz_test_custom" || list[len(list)-1].Order() != 999 {
		t.Fatalf("自定义策略未按 Order 排到末尾：%+v", list)
	}
	// 同名注册覆盖
	RegisterDispatchStrategy(&dispatchStrategy{name: "zz_test_custom", order: 5, apply: custom.apply})
	found := false
	for _, s := range DispatchStrategies() {
		if s.Name() == "zz_test_custom" {
			found = true
			if s.Order() != 5 {
				t.Fatalf("同名注册应覆盖：%d", s.Order())
			}
		}
	}
	if !found {
		t.Fatal("覆盖后策略丢失")
	}
}

func TestDispatchStrategyEnabledRules(t *testing.T) {
	list := DispatchStrategies()
	cfg := StrategyConfig{Primary: StrategyCost}
	for _, s := range list {
		ordering := s.Order() >= StrategyOrderCost
		if got, want := s.Enabled(cfg), !ordering || s.Name() == StrategyCost; got != want {
			t.Fatalf("默认配置下 %s Enabled=%v want=%v", s.Name(), got, want)
		}
	}
	cfg.Disabled = map[string]bool{StrategyCost: true, StrategyHealth: true}
	cfg.ExtraEnabled = map[string]bool{StrategySuccessRate: true, StrategyCapability: true}
	byName := map[string]Strategy{}
	for _, s := range list {
		byName[s.Name()] = s
	}
	if byName[StrategyHealth].Enabled(cfg) {
		t.Fatal("显式禁用的过滤策略仍启用")
	}
	if byName[StrategyCost].Enabled(cfg) {
		t.Fatal("显式禁用的主排序策略仍启用")
	}
	if !byName[StrategySuccessRate].Enabled(cfg) {
		t.Fatal("ExtraEnabled 的排序策略未启用")
	}
	if !byName[StrategyCapability].Enabled(cfg) {
		t.Fatal("过滤策略默认应启用")
	}
}

func TestDispatchStrategyReproducibleWithSeed(t *testing.T) {
	sources := []map[string]any{dispatchTestSource(1, nil), dispatchTestSource(2, nil)}
	accounts := map[int][]map[string]any{
		1: {dispatchTestAccount(11, map[string]any{"weight": 1})},
		2: {dispatchTestAccount(21, map[string]any{"weight": 5})},
	}
	var firstID int
	var firstOrder string
	for run := 0; run < 3; run++ {
		ctx := dispatchTestCtx(DispatchRequest{RequestID: "r1"}, sources, accounts)
		ctx.Config = StrategyConfig{Primary: StrategyWeighted}
		ctx.Rand = rand.New(rand.NewSource(42))
		dec := ctx.App.dispatchWithContext(ctx)
		if dec.Chosen == nil {
			t.Fatal("应有选择")
		}
		order := ""
		for _, c := range dec.Candidates {
			order += Itoa(c.AccountID) + ","
		}
		if run == 0 {
			firstID, firstOrder = dec.Chosen.AccountID, order
			continue
		}
		if dec.Chosen.AccountID != firstID || order != firstOrder {
			t.Fatalf("固定种子结果不可复现：run0=%d/%s run%d=%d/%s", firstID, firstOrder, run, dec.Chosen.AccountID, order)
		}
	}
}

func TestDispatchManualOverridesWeightAndHealthStillApplies(t *testing.T) {
	sources := []map[string]any{dispatchTestSource(1, nil), dispatchTestSource(2, nil)}
	accounts := map[int][]map[string]any{
		1: {dispatchTestAccount(11, map[string]any{"weight": 100})},
		2: {
			dispatchTestAccount(22, map[string]any{"weight": 1}),
			dispatchTestAccount(21, map[string]any{"weight": 1000}),
		},
	}
	// 手动只指定渠道 2：权重不生效，保持候选原顺序（22 在前）
	ctx := dispatchTestCtx(DispatchRequest{Manual: &ManualTarget{ChannelID: 2}}, sources, accounts)
	ctx.Config = StrategyConfig{Primary: StrategyWeighted}
	ctx.Rand = rand.New(rand.NewSource(7))
	dec := ctx.App.dispatchWithContext(ctx)
	if dec.Chosen == nil || dec.Chosen.ChannelID != 2 || dec.Chosen.AccountID != 22 {
		t.Fatalf("手动指定时权重不应生效：%+v", dec.Chosen)
	}
	// 手动指定账号但该账号熔断：健康策略仍生效 → 无候选
	ctx2 := dispatchTestCtx(DispatchRequest{Manual: &ManualTarget{ChannelID: 2, AccountID: 22}}, sources, accounts)
	ctx2.Hooks.CircuitAllow = func(scope string, id int) bool { return !(scope == "account" && id == 22) }
	dec2 := ctx2.App.dispatchWithContext(ctx2)
	if dec2.Chosen != nil || len(dec2.Candidates) != 0 {
		t.Fatalf("手动指定也不能绕过熔断：%+v", dec2.Candidates)
	}
	if !hasExcluded(dec2.Excluded, "account", 22, "circuit_open") {
		t.Fatalf("应记录熔断排除：%+v", dec2.Excluded)
	}
}

func TestDispatchTierStrategyMasks(t *testing.T) {
	mask := 1 // 仅允许 tier 0
	ctx := &DispatchContext{
		Req:   DispatchRequest{PublicModel: "m", TierMask: &mask},
		Hooks: &DispatchHooks{CircuitAllow: func(string, int) bool { return true }},
	}
	cands := []DispatchCandidate{
		{ChannelID: 1, AccountID: 11, Channel: dispatchTestSource(1, map[string]any{"tier": 0})},
		{ChannelID: 2, AccountID: 21, Channel: dispatchTestSource(2, map[string]any{"tier": 1})},
	}
	out := applyTierStrategy(ctx, cands)
	if len(out) != 1 || out[0].ChannelID != 1 {
		t.Fatalf("档位策略过滤错误：%+v", out)
	}
	if !hasExcluded(ctx.Excluded, "channel", 2, "tier_denied") {
		t.Fatalf("缺少 tier_denied：%+v", ctx.Excluded)
	}
}

func TestDispatchHealthConcurrencyRateStrategiesDirect(t *testing.T) {
	ctx := &DispatchContext{
		Now: fixedTestNow(),
		Hooks: &DispatchHooks{
			CircuitAllow:         func(scope string, id int) bool { return !(scope == "channel" && id == 5) },
			AccountConcurrency:   func(int) int { return 3 },
			AccountRPMExceeded:   func(int, *int) bool { return true },
			AccountTPMAllowed:    func(int, *int) bool { return false },
			KeyCooldown:          func(int) bool { return false },
			QuotaCooldown:        func(map[string]any, map[string]any) bool { return false },
			CreditExhausted:      func(map[string]any, map[string]any) bool { return false },
			SourceCooldown:       func(int) bool { return false },
			ChannelConcurrencyOK: func(int, int) bool { return true },
		},
	}
	cands := []DispatchCandidate{
		{ChannelID: 5, AccountID: 51, Channel: dispatchTestSource(5, nil), Account: dispatchTestAccount(51, nil)},
		{ChannelID: 6, AccountID: 61, Channel: dispatchTestSource(6, nil), Account: dispatchTestAccount(61, map[string]any{"max_concurrency": 2})},
		{ChannelID: 7, AccountID: 71, Channel: dispatchTestSource(7, nil), Account: dispatchTestAccount(71, map[string]any{"rpm_limit": 5})},
		{ChannelID: 8, AccountID: 81, Channel: dispatchTestSource(8, nil), Account: dispatchTestAccount(81, map[string]any{"tpm_limit": 100})},
	}
	afterHealth := applyHealthStrategy(ctx, cands)
	if len(afterHealth) != 3 || afterHealth[0].ChannelID != 6 {
		t.Fatalf("健康策略过滤错误：%+v", afterHealth)
	}
	afterConc := applyConcurrencyStrategy(ctx, afterHealth)
	if len(afterConc) != 2 || !hasExcluded(ctx.Excluded, "account", 61, "concurrency_limit") {
		t.Fatalf("并发策略过滤错误：%+v", afterConc)
	}
	afterRate := applyRateStrategy(ctx, afterConc)
	if len(afterRate) != 0 ||
		!hasExcluded(ctx.Excluded, "account", 71, "rpm_limit") ||
		!hasExcluded(ctx.Excluded, "account", 81, "tpm_limit") {
		t.Fatalf("限流策略过滤错误：%+v ex=%+v", afterRate, ctx.Excluded)
	}
}

func TestDispatchCostStrategyOrder(t *testing.T) {
	app := noSettingsApp()
	ctx := &DispatchContext{App: app}
	cands := []DispatchCandidate{
		{ChannelID: 1, AccountID: 11, Cost: 0.8},
		{ChannelID: 2, AccountID: 21, Cost: -1}, // 未知
		{ChannelID: 3, AccountID: 31, Cost: 0.2},
	}
	out := applyCostStrategy(ctx, cands)
	if len(out) != 3 || out[0].ChannelID != 3 || out[1].ChannelID != 1 || out[2].ChannelID != 2 {
		t.Fatalf("成本升序且未知排后错误：%+v", out)
	}
	if out[0].StrategyRank != StrategyOrderCost || out[0].Strategy != StrategyCost {
		t.Fatalf("成本策略标记错误：%+v", out[0])
	}
	if out[0].Score <= out[1].Score || out[2].Score != 0 {
		t.Fatalf("成本分值应随成本递减、未知为 0：%+v", out)
	}
}

func TestDispatchRoundRobinRotatesAndRedisFallback(t *testing.T) {
	app := noSettingsApp() // 无 Redis：退化本地计数
	cands := []DispatchCandidate{
		{ChannelID: 9001, AccountID: 11},
		{ChannelID: 9001, AccountID: 12},
		{ChannelID: 9001, AccountID: 13},
	}
	var got []int
	for i := 0; i < 4; i++ {
		ctx := &DispatchContext{App: app}
		ctx.init()
		out := applyRoundRobinStrategy(ctx, append([]DispatchCandidate(nil), cands...))
		got = append(got, out[0].AccountID)
		if out[0].StrategyRank != StrategyOrderRoundRobin {
			t.Fatalf("轮询策略标记错误：%+v", out[0])
		}
	}
	want := []int{11, 12, 13, 11}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("轮询顺序错误：got %v want %v", got, want)
		}
	}
	// 手动指定时轮询不生效：保持输入顺序
	ctx := &DispatchContext{App: app, Req: DispatchRequest{Manual: &ManualTarget{ChannelID: 9001}}}
	ctx.init()
	out := applyRoundRobinStrategy(ctx, append([]DispatchCandidate(nil), cands...))
	if out[0].AccountID != 11 || out[1].AccountID != 12 {
		t.Fatalf("手动指定时轮询不应重排：%+v", out)
	}
}

func TestDispatchLeastConcurrencyStrategy(t *testing.T) {
	ctx := &DispatchContext{Hooks: &DispatchHooks{
		AccountConcurrency: func(id int) int {
			return map[int]int{11: 3, 21: 1, 31: 2}[id]
		},
	}}
	cands := []DispatchCandidate{
		{ChannelID: 1, AccountID: 11},
		{ChannelID: 2, AccountID: 21},
		{ChannelID: 3, AccountID: 31},
	}
	out := applyLeastConcurrencyStrategy(ctx, cands)
	if out[0].AccountID != 21 || out[1].AccountID != 31 || out[2].AccountID != 11 {
		t.Fatalf("最少并发排序错误：%+v", out)
	}
	if out[0].Score <= out[1].Score || out[1].Score <= out[2].Score {
		t.Fatalf("并发分应随并发递减：%+v", out)
	}
}

func TestDispatchLowestLatencyStrategy(t *testing.T) {
	ctx := &DispatchContext{}
	cands := []DispatchCandidate{
		{ChannelID: 1, AccountID: 11, LatencyMs: 0}, // 无数据 → 排后
		{ChannelID: 2, AccountID: 21, LatencyMs: 500},
		{ChannelID: 3, AccountID: 31, LatencyMs: 100},
	}
	out := applyLowestLatencyStrategy(ctx, cands)
	if out[0].ChannelID != 3 || out[1].ChannelID != 2 || out[2].ChannelID != 1 {
		t.Fatalf("延迟升序且无数据排后错误：%+v", out)
	}
	if out[2].Score != 0 || out[0].Score <= out[1].Score {
		t.Fatalf("延迟分值错误：%+v", out)
	}
}

func TestDispatchSuccessRateStrategy(t *testing.T) {
	ctx := &DispatchContext{Stats: &DispatchStats{
		SuccessRate: map[int]float64{1: 0.5, 2: 0.9, 3: 0.1},
	}}
	cands := []DispatchCandidate{
		{ChannelID: 1, AccountID: 11},
		{ChannelID: 2, AccountID: 21},
		{ChannelID: 3, AccountID: 31},
	}
	out := applySuccessRateStrategy(ctx, cands)
	if out[0].ChannelID != 2 || out[1].ChannelID != 1 || out[2].ChannelID != 3 {
		t.Fatalf("成功率降序错误：%+v", out)
	}
	// 无历史数据：中性值 0.5，保持稳定顺序
	ctx2 := &DispatchContext{}
	out2 := applySuccessRateStrategy(ctx2, cands)
	for i, c := range out2 {
		if c.SuccessRate != dispatchSuccessNeutral {
			t.Fatalf("无数据应使用中性值：%+v", c)
		}
		if c.ChannelID != cands[i].ChannelID {
			t.Fatalf("中性值应保持原顺序：%+v", out2)
		}
	}
}

func TestDispatchSingleCandidateBoundary(t *testing.T) {
	sources := []map[string]any{dispatchTestSource(1, nil)}
	accounts := map[int][]map[string]any{1: {dispatchTestAccount(11, nil)}}
	for _, primary := range []string{
		StrategyWeighted, StrategyRoundRobin, StrategyLeastConcurrency,
		StrategyLowestLatency, StrategySuccessRate, StrategyCost,
	} {
		ctx := dispatchTestCtx(DispatchRequest{PublicModel: "m"}, sources, accounts)
		ctx.Config = StrategyConfig{Primary: primary}
		dec := ctx.App.dispatchWithContext(ctx)
		if dec.Chosen == nil || dec.Chosen.ChannelID != 1 || dec.Chosen.AccountID != 11 {
			t.Fatalf("单候选在策略 %s 下应正常选中：%+v", primary, dec)
		}
	}
}
