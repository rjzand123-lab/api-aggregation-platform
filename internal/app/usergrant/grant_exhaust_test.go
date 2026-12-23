// 分项包「用尽」两种口径的对照测试（2026-12-06）。
//
// ## 为什么要专门测这个
//
// 「任一项满即用尽」与「等价总量用尽」在真实用户画像下结论**相反**：
// 偏科用户前者极早停摆，后者能跑满总量。这不是精度差异，是产品行为差异，
// 必须用真实包的额度数字钉住，否则改一行 partPolicy 就可能悄悄改掉产品规则。
//
// 数字来源：docs/token-plan/产品规则总纲.md 第四节，初级包 10 元
// 总额度 50,251,256，按 90% / 8.5% / 1.5% 派生三项，输出分项吸收舍入差。
package usergrant

import "testing"

// 初级包 10 元的三项额度（与产品规则总纲一致）
const (
	packHit  = int64(45_226_130)
	packMiss = int64(4_271_357)
	packOut  = int64(753_769)
)

// primaryPack 一份未消耗的初级包
func primaryPack() *Grant {
	return &Grant{
		Enabled: true, TierMask: 1,
		TokenLimitHit: packHit, TokenLimitMiss: packMiss, TokenLimitOut: packOut,
	}
}

// usePolicy 临时切换口径并在测试结束时还原
func usePolicy(t *testing.T, p PartExhaustPolicy) {
	t.Helper()
	old := SetPartExhaustPolicy(p)
	t.Cleanup(func() { SetPartExhaustPolicy(old) })
}

// TestExhaustAnyPartStopsOnOutOnlyUser 纯输出用户：任一项口径下极早停摆
//
// 只输出、不读长上下文 → 输出 75 万先耗尽，命中与未命中一点没用。
// 这正是 PolicyAnyPart 的代价：用户感知是「买了 5025 万 token，
// 用了 75 万就没了」。
func TestExhaustAnyPartStopsOnOutOnlyUser(t *testing.T) {
	usePolicy(t, PolicyAnyPart)
	g := primaryPack()
	g.TokenUsedOut = packOut // 输出耗尽，其余两项为 0

	if !g.Exhausted() {
		t.Fatal("任一项口径下输出耗尽必须判为用尽")
	}
	if got := NewGrantSet([]*Grant{g}).Active(judgeNow); len(got) != 0 {
		t.Fatalf("已用尽的分项包必须被 Active() 剔除，实际还剩 %d 条", len(got))
	}
	// 剩余量仍然很大，正是「用户无法理解」的那部分
	if rem := g.RemainingTokens(); rem != packHit+packMiss {
		t.Fatalf("剩余量应为未动的命中+未命中 %d，实际 %d", packHit+packMiss, rem)
	}
}

// TestExhaustTotalKeepsOutOnlyUserRunning 纯输出用户：总量口径下继续可用
//
// 同样的状态在 PolicyTotal 下**不算用尽**——三项可以互相顶替，
// 这是它「友好」的来源，也是「输出额度已为 0 却仍放行」那个窗口的来源。
func TestExhaustTotalKeepsOutOnlyUserRunning(t *testing.T) {
	usePolicy(t, PolicyTotal)
	g := primaryPack()
	g.TokenUsedOut = packOut

	if g.Exhausted() {
		t.Fatal("总量口径下输出耗尽但总量未耗尽时不该判为用尽")
	}
	if got := NewGrantSet([]*Grant{g}).Active(judgeNow); len(got) != 1 {
		t.Fatalf("总量口径下该包应仍在 Active() 里，实际 %d 条", len(got))
	}
}

// TestExhaustTotalStopsWhenTotalConsumed 总量口径：三项都扣完才停
func TestExhaustTotalStopsWhenTotalConsumed(t *testing.T) {
	usePolicy(t, PolicyTotal)
	g := primaryPack()
	g.TokenUsedHit, g.TokenUsedMiss, g.TokenUsedOut = packHit, packMiss, packOut

	if !g.Exhausted() {
		t.Fatal("三项全部耗尽时两种口径都必须判为用尽")
	}
}

// TestExhaustAnyPartHitFirstByProjectProfile 项目实测画像：命中先耗尽
//
// 命中 96.4% / 未命中 3.5% / 输出 0.5% 消耗 1 亿原始 token：
// 命中用量 9640 万 = 额度的 213%，先爆。此时两种口径结论一致（都停），
// 差别只在于总量口径下另外两项其实还有余量。
func TestExhaustAnyPartHitFirstByProjectProfile(t *testing.T) {
	usePolicy(t, PolicyAnyPart)
	g := primaryPack()
	g.TokenUsedHit = packHit // 命中先耗尽

	if !g.Exhausted() {
		t.Fatal("命中耗尽后必须判为用尽")
	}
}

// TestExhaustPolicyDefaultIsAnyPart 默认口径不得被单方面改掉
//
// 改默认等于改产品规则，必须由需求方确认。这里钉住现状，
// 防止「顺手调一下」把停摆语义改掉却没人发现。
func TestExhaustPolicyDefaultIsAnyPart(t *testing.T) {
	if DefaultPartExhaustPolicy != PolicyAnyPart {
		t.Fatal("默认口径被改了：这属于产品规则变更，需需求方确认")
	}
	// 还原到默认后，零值 Grant 上的行为应与 PolicyAnyPart 一致
	usePolicy(t, DefaultPartExhaustPolicy)
	g := primaryPack()
	g.TokenUsedOut = packOut
	if !g.Exhausted() {
		t.Fatal("默认口径下输出耗尽应判为用尽")
	}
}

// TestExhaustLegacyIgnoredByPolicy 历史包不受分项口径影响
//
// 历史包没有三项，任何分项策略对它都不适用；否则改一次策略
// 就会让所有存量包的可用量突变。
func TestExhaustLegacyIgnoredByPolicy(t *testing.T) {
	for _, p := range []PartExhaustPolicy{PolicyAnyPart, PolicyTotal} {
		usePolicy(t, p)
		legacy := &Grant{TokenLimit: 1000, TokenUsed: 400}
		if legacy.Exhausted() {
			t.Fatalf("策略 %v 下历史包不该被判为用尽（已用 400/1000）", p)
		}
		full := &Grant{TokenLimit: 1000, TokenUsed: 1000}
		if !full.Exhausted() {
			t.Fatalf("策略 %v 下历史包用满必须判为用尽", p)
		}
	}
}
