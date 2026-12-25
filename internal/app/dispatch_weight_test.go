// 权重调度测试：权重组合、加权分布偏差、0 权重保底、全 0 退化（离线）。
package app

import (
	"math"
	"math/rand"
	"testing"
)

func TestWeightEffectiveCombination(t *testing.T) {
	cases := []struct {
		src    string
		ch, ac int
		want   int
	}{
		{WeightSourceChannelThenAccount, 100, 100, 10000},
		{WeightSourceChannelThenAccount, 2, 3, 6},
		{WeightSourceChannelThenAccount, 0, 5, 0},
		{WeightSourceChannelThenAccount, -3, 5, 0},
		{WeightSourceChannel, 7, 99, 7},
		{WeightSourceChannel, 0, 99, 0},
		{WeightSourceAccount, 99, 4, 4},
		{WeightSourceAccount, 99, -1, 0},
		{"", 2, 3, 6},
	}
	for _, c := range cases {
		if got := effectiveWeight(c.ch, c.ac, c.src); got != c.want {
			t.Fatalf("effectiveWeight(%d,%d,%q)=%d want %d", c.ch, c.ac, c.src, got, c.want)
		}
	}
}

// TestWeightDistribution 大样本加权分布：权重 1:3 → 首选概率约 25% / 75%。
func TestWeightDistribution(t *testing.T) {
	sources := []map[string]any{dispatchTestSource(1, nil)}
	accounts := map[int][]map[string]any{
		1: {
			dispatchTestAccount(11, map[string]any{"weight": 1}),
			dispatchTestAccount(12, map[string]any{"weight": 3}),
		},
	}
	rnd := rand.New(rand.NewSource(20261225))
	const samples = 6000
	counts := map[int]int{}
	for i := 0; i < samples; i++ {
		ctx := dispatchTestCtx(DispatchRequest{RequestID: "w"}, sources, accounts)
		ctx.Config = StrategyConfig{Primary: StrategyWeighted}
		ctx.Rand = rnd
		dec := ctx.App.dispatchWithContext(ctx)
		if dec.Chosen == nil {
			t.Fatal("应有选择")
		}
		counts[dec.Chosen.AccountID]++
	}
	p11 := float64(counts[11]) / float64(samples)
	p12 := float64(counts[12]) / float64(samples)
	const want = 0.25
	const tol = 0.04
	if math.Abs(p11-want) > tol || math.Abs(p12-(1-want)) > tol {
		t.Fatalf("权重分布偏差过大：p11=%.4f p12=%.4f（期望约 %.2f/%.2f，容差 %.2f）",
			p11, p12, want, 1-want, tol)
	}
}

// TestWeightDistributionChannelTimesAccount 渠道权重 × 账号权重共同决定分布。
func TestWeightDistributionChannelTimesAccount(t *testing.T) {
	sources := []map[string]any{
		dispatchTestSource(1, map[string]any{"weight": 1}),
		dispatchTestSource(2, map[string]any{"weight": 2}),
	}
	accounts := map[int][]map[string]any{
		1: {dispatchTestAccount(11, map[string]any{"weight": 100})},
		2: {dispatchTestAccount(21, map[string]any{"weight": 100})},
	}
	rnd := rand.New(rand.NewSource(7))
	const samples = 3000
	firstChannel := 0
	for i := 0; i < samples; i++ {
		ctx := dispatchTestCtx(DispatchRequest{RequestID: "wc"}, sources, accounts)
		ctx.Config = StrategyConfig{Primary: StrategyWeighted}
		ctx.Rand = rnd
		dec := ctx.App.dispatchWithContext(ctx)
		if dec.Chosen == nil {
			t.Fatal("应有选择")
		}
		firstChannel += dec.Chosen.ChannelID
	}
	// ch1 概率 1/3，ch2 2/3 → 期望通道和 = 3000*(1/3*1 + 2/3*2) = 5000
	got := float64(firstChannel) / float64(samples)
	if math.Abs(got-1.6667) > 0.05 {
		t.Fatalf("渠道×账号权重分布偏差：平均通道号 %.4f（期望约 1.6667）", got)
	}
}

func TestWeightZeroOnlyFallback(t *testing.T) {
	sources := []map[string]any{dispatchTestSource(1, nil)}
	accounts := map[int][]map[string]any{
		1: {
			dispatchTestAccount(11, map[string]any{"weight": 0}),
			dispatchTestAccount(12, map[string]any{"weight": 5}),
			dispatchTestAccount(13, map[string]any{"weight": 0}),
		},
	}
	for seed := int64(1); seed <= 10; seed++ {
		ctx := dispatchTestCtx(DispatchRequest{}, sources, accounts)
		ctx.Config = StrategyConfig{Primary: StrategyWeighted}
		ctx.Rand = rand.New(rand.NewSource(seed))
		dec := ctx.App.dispatchWithContext(ctx)
		if dec.Chosen == nil || dec.Chosen.AccountID != 12 {
			t.Fatalf("正权重存在时 0 权重不应首选：seed=%d chosen=%+v", seed, dec.Chosen)
		}
		if len(dec.Candidates) != 3 || dec.Candidates[0].AccountID != 12 {
			t.Fatalf("0 权重应排在正权重之后：%+v", dec.Candidates)
		}
	}
}

func TestWeightAllZeroFallsBackToOrder(t *testing.T) {
	sources := []map[string]any{dispatchTestSource(1, nil)}
	accounts := map[int][]map[string]any{
		1: {
			dispatchTestAccount(11, map[string]any{"weight": 0}),
			dispatchTestAccount(12, map[string]any{"weight": 0}),
		},
	}
	for seed := int64(1); seed <= 10; seed++ {
		ctx := dispatchTestCtx(DispatchRequest{}, sources, accounts)
		ctx.Config = StrategyConfig{Primary: StrategyWeighted}
		ctx.Rand = rand.New(rand.NewSource(seed))
		dec := ctx.App.dispatchWithContext(ctx)
		if dec.Chosen == nil || dec.Chosen.AccountID != 11 {
			t.Fatalf("全 0 权应退化为原顺序：seed=%d chosen=%+v", seed, dec.Chosen)
		}
		if len(dec.Candidates) != 2 || dec.Candidates[0].Score != 0 {
			t.Fatalf("全 0 权重分值应为 0：%+v", dec.Candidates)
		}
	}
}
