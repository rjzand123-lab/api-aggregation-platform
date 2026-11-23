// 源级分钟限流的回归测试。
//
// 事故（2026-11-22 修复）：SourceRateLimited 名为「查询是否限流」，
// 实现却是「Redis INCR 后返回是否超限」，且唯一调用点在
// selector.SourceCandidates 的候选源循环内部。于是**一次用户请求**
// 会给该请求能看到的每个源都 +1：
//
//	别名 deepseek-flash 后面挂 5 个源兜底 → 请求 1 次，5 个源各 +1
//	60 次请求后 → 5 个源同时到 61，全部越过 60/分钟上限
//	第 61 次请求候选为空 → 503「模型没有可用的 API 源」
//
// 兜底源越多耗尽越快，正好抵消了别名故障转移的设计目的。
// 修复：判断改纯只读（Redis GET / DB SELECT），计数移到 attempt()
// ——唯一真正发往上游的出口，由 RateHitSource 显式执行。
package app

import (
	"fmt"
	"testing"
)

// clearSourceRate 清理本进程测试造成的限流键
func clearSourceRate(a *App) {
	if keys, err := a.Redis.Keys("rate:source:*"); err == nil {
		for _, k := range keys {
			a.Redis.Del(k)
		}
	}
}

// TestRateLimitedIsReadOnly 查询限流状态绝不能产生计数
//
// 这是本事故的核心断言：若这里失败，说明「查一次算一次」的缺陷复活了。
//
// 注意不能断言「计数必须为空」：同包其它测试（live_upstream_test 等）会真的
// 打上游并调用 RateHitSource，留下计数是正常的。正确断言是「查询前后计数不变」。
func TestRateLimitedIsReadOnly(t *testing.T) {
	a := testApp(t)
	defer clearSourceRate(a)

	sources := a.SourcesEnabled()
	if len(sources) == 0 {
		t.Skip("库里没有启用源")
	}
	sid := intOf(sources[0], "id")
	key := "rate:source:" + itoa(sid)

	before, _ := a.Redis.Get(key)
	for i := 0; i < 200; i++ {
		a.SourceRateLimited(sid, "")
	}
	after, _ := a.Redis.Get(key)

	if before != after {
		t.Fatalf("❌ 查询限流状态改变了计数：%q → %q（读操作写脏了配额）", before, after)
	}
}

// TestRateHitThenLimited 显式计数达到阈值后才判为限流
func TestRateHitThenLimited(t *testing.T) {
	a := testApp(t)
	clearSourceRate(a)
	defer clearSourceRate(a)

	sources := a.SourcesEnabled()
	if len(sources) == 0 {
		t.Skip("库里没有启用源")
	}
	sid := intOf(sources[0], "id")
	limit := a.Cfg.Limits.SourceMinute
	if limit <= 0 {
		limit = 60
	}

	for i := 0; i < limit; i++ {
		a.RateHitSource(sid)
	}
	if !a.SourceRateLimited(sid, "") {
		t.Fatalf("计数达到阈值 %d 后仍未判定为限流", limit)
	}
}

// TestCandidatesCountOncePerRequest 一次选源只能消耗一个源的配额
//
// 修复前：候选循环里每个源都 +1，一次请求消耗 N 份配额。
// 修复后：选源阶段完全不计数，候选数不随时间衰减。
func TestCandidatesCountOncePerRequest(t *testing.T) {
	a := testApp(t)
	clearSourceRate(a)
	defer clearSourceRate(a)

	// 找一个多源兜底的模型（依赖别名或同名模型）
	modelSet := map[string]int{}
	for _, s := range a.SourcesEnabled() {
		if IsRelaySource(s) {
			continue
		}
		names := jsonStrings(strOf(s, "models"))
		am := SourceAliasMap(s)
		for _, m := range names {
			if m == "*" || m == "" {
				continue
			}
			pub := m
			if al, ok := am[m]; ok {
				pub = al
			}
			modelSet[pub]++
		}
	}
	bestModel, bestN := "", 0
	for m, n := range modelSet {
		if n > bestN {
			bestModel, bestN = m, n
		}
	}
	if bestN < 2 {
		t.Skip("没有多源模型，无法验证配额消耗")
	}

	kt := 5
	mask := 15
	first := a.SourceCandidates(bestModel, nil, SelectCtx{KeyType: &kt, TierMask: &mask})
	if len(first) == 0 {
		t.Skip("首个候选为空，环境不满足")
	}

	// 连续选源 limit+10 次（远超阈值）：候选数不得衰减
	for i := 0; i < 70; i++ {
		c := a.SourceCandidates(bestModel, nil, SelectCtx{KeyType: &kt, TierMask: &mask})
		if len(c) != len(first) {
			t.Fatalf("❌ 第 %d 次选源候选数从 %d 变成 %d —— 选源阶段仍在消耗配额",
				i+1, len(first), len(c))
		}
	}
	fmt.Printf("模型 %s 有 %d 个兜底源，连续选源 70 次候选数恒定 —— 无配额泄漏\n",
		bestModel, len(first))
}
