// 分项额度判定方法的回归测试（2026-12-06）。
//
// ## 为什么必须有这一组
//
// 分项包最容易踩的不是扣减算错，而是**判定方法还只看单列**：
//
//	分项包只填 token_limit_hit/miss/out，token_limit 留默认 0
//	→ 旧 Unlimited() 认为 0 = 不限量
//	→ Exhausted() 永远 false → Active() 永不剔除该批
//	→ EffectiveTierMask 永远叠加该档位
//	→ 这个包**永远用不尽**，等于白送无限额度。
//
// 这是资损级问题，比扣减算错更严重，所以单独成文件钉住。
package usergrant

import (
	"testing"
	"time"
)

var judgeNow = time.Date(2026, 12, 6, 12, 0, 0, 0, time.Local)

// TestPartsGrantNeverUnlimited 分项包即使 token_limit 为 0 也绝不算不限量
func TestPartsGrantNeverUnlimited(t *testing.T) {
	g := &Grant{
		Enabled: true, TierMask: 1,
		TokenLimitHit: 900_000, TokenLimitMiss: 85_000, TokenLimitOut: 15_000,
		// TokenLimit 故意留 0：模拟落库方漏写镜像
	}
	if g.Unlimited() {
		t.Fatal("分项包的 token_limit 为 0 时绝不能被判成不限量（会白送无限额度）")
	}
	if g.RemainingTokens() <= 0 {
		t.Fatalf("分项包剩余量应为三项之和，实际 %d", g.RemainingTokens())
	}
	// Active() 必须能把它算成有效批次
	if got := NewGrantSet([]*Grant{g}).Active(judgeNow); len(got) != 1 {
		t.Fatalf("有剩余的分项包必须留在 Active() 里，实际 %d 条", len(got))
	}
}

// TestPartsGrantExhaustedWhenAnyPartFull 任一分项耗尽即算用尽
//
// 不能等三项全满：输出额度耗尽后每次调用都扣不动输出，
// 那部分全部落进「未覆盖量」，而用户看到的包还剩一大截。
func TestPartsGrantExhaustedWhenAnyPartFull(t *testing.T) {
	g := &Grant{
		Enabled: true, TierMask: 1,
		TokenLimitHit: 900_000, TokenLimitMiss: 85_000, TokenLimitOut: 15_000,
		TokenUsedOut: 15_000, // 只有输出耗尽
	}
	if !g.Exhausted() {
		t.Fatal("输出分项耗尽后必须判为用尽（任一项满即用尽）")
	}
	if got := NewGrantSet([]*Grant{g}).Active(judgeNow); len(got) != 0 {
		t.Fatalf("已用尽的分项包必须被 Active() 剔除，实际还剩 %d 条", len(got))
	}
}

// TestPartsGrantZeroPartCountsAsNoQuota 某一项额度为 0 按「无额度」处理
//
// 若把 0 当「该分项不限量」，一次漏写就是无限免费输出（最贵的分项）。
func TestPartsGrantZeroPartCountsAsNoQuota(t *testing.T) {
	g := &Grant{
		Enabled: true, TierMask: 1,
		TokenLimitHit: 900_000, TokenLimitMiss: 85_000, // 输出项漏写 = 0
	}
	if !g.Exhausted() {
		t.Fatal("输出额度为 0 必须判为用尽（方向是少放行，不是白送）")
	}
}

// TestLegacyGrantBehaviourUnchanged 历史包（三项全 0）行为逐字不变
func TestLegacyGrantBehaviourUnchanged(t *testing.T) {
	cases := []struct {
		name    string
		g       *Grant
		unlim   bool
		exhaust bool
		remain  int64
	}{
		{"有剩余", &Grant{TokenLimit: 1000, TokenUsed: 400}, false, false, 600},
		{"刚好用完", &Grant{TokenLimit: 1000, TokenUsed: 1000}, false, true, 0},
		{"扣穿脏数据", &Grant{TokenLimit: 1000, TokenUsed: 1200}, false, true, 0},
		{"不限量", &Grant{TokenLimit: 0}, true, false, -1},
	}
	for _, c := range cases {
		if got := c.g.Unlimited(); got != c.unlim {
			t.Errorf("%s: Unlimited=%v 期望 %v", c.name, got, c.unlim)
		}
		if got := c.g.Exhausted(); got != c.exhaust {
			t.Errorf("%s: Exhausted=%v 期望 %v", c.name, got, c.exhaust)
		}
		if got := c.g.RemainingTokens(); got != c.remain {
			t.Errorf("%s: RemainingTokens=%d 期望 %d", c.name, got, c.remain)
		}
	}
}

// TestEquivalentTokensAnchorIdentity 基准成色下等价总量 = 原始 token 总数
//
// 这是「包额度与售价不漂移」的判据：100 万原始 token 按当前基准成色
// 折回的等价总量必须仍是 100 万，否则卖包时标定的额度与实际可消费量脱钩。
//
// ## 为什么夹具与 anchorUsage 分开（2026-12-06）
//
// anchorUsage 是 90/8.5/1.5 的固定夹具，被 30 多处测试引用（锚模型扣减、
// 倍率、镜像列等），它验证的是「倍率与扣减关系」，与比例无关，不该动。
//
// 但恒等关系**只能对一种比例成立**：
//
//	PlanBasePrice=0.398  → 90/8.5/1.5 恒等
//	PlanBasePrice=0.2905 → 93/6/1 恒等（2026-12-06 至 2026-12-07）
//	PlanBasePrice=0.316  → 92/7/1 恒等（当前）
//
// 商品实际按 92/7/1 拆分（见数据库 products.tokens_*），所以恒等测试
// 必须用 92/7/1 的夹具，否则测的是一个商品根本不使用的比例。
func TestEquivalentTokensAnchorIdentity(t *testing.T) {
	// 当前基准成色 92/7/1，总额 100 万
	cur := PartUsage{Hit: 920_000, Miss: 70_000, Out: 10_000}
	if got := EquivalentTokens(cur); got != 1_000_000 {
		t.Fatalf("当前基准成色下等价总量应恒等于 1000000，实际 %d", got)
	}
}

// TestMultiplierNormalizeZeroIsOne 零/负倍率按 1 处理
//
// 0 会让扣减量恒为 0 = 白送；负数会倒赚额度。漏填时按 1 是唯一
// 不放大资损的方向。
func TestMultiplierNormalizeZeroIsOne(t *testing.T) {
	got := anchorUsage.Scaled(PartMultiplier{})
	if got != anchorUsage {
		t.Fatalf("零值倍率应等价于 1，实际 %+v", got)
	}
	neg := anchorUsage.Scaled(PartMultiplier{Hit: -2, Miss: 0, Out: 1})
	if neg.Hit != anchorUsage.Hit || neg.Out != anchorUsage.Out {
		t.Fatalf("负/零倍率必须回落 1，实际 %+v", neg)
	}
}
