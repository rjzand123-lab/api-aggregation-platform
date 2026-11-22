package app

import (
	"testing"
	"time"
)

// TestTierHintFiltersSources 档位前缀必须作为硬约束过滤源
//
// 回归的原始缺陷：SelectCtx 早期没有 TierHint 字段，「中等/glm-5.3-flash」
// 在只有 tier=0 和 tier=2 的源时仍被放行（返回 200），PHP 侧则正确返回 503。
// 根因是前缀解析出的 tier 从未传给选源逻辑。
//
// 测试数据纪律（2026-11-22 修订）：早期版本直接拿线上模型 `glm-5.3-flash`
// 断言「tier=2 有源」——而那个唯一 tier=2 的源（b.ai）后来被停用了，
// 测试就莫名其妙变红，报错信息还指向选源逻辑，极易误导。
// 现在改为**自己建三档临时源 + 临时模型**，跑完即清理：
// 断言只取决于代码逻辑，与线上源配置完全解耦。
func TestTierHintFiltersSources(t *testing.T) {
	a := testApp(t)
	if a.DB == nil {
		t.Skip("no db")
	}
	keyType := 5
	mask := 15

	// 造一个只在下述档位存在的模型，避免与线上任何模型撞车
	model := "__tierhint_" + itoa(int(time.Now().UnixNano()%1e9))

	// 建 tier=0 / tier=2 两个启用源（故意**不建** tier=1 和 tier=3）
	// 这正是原缺陷的场景：「中等」前缀应当无源可用。
	mk := func(tier int) int {
		_, lastID, err := a.DB.Exec(
			`INSERT INTO api_sources (user_id, name, base_url, protocol, tier, models, status, priority)
			 VALUES (NULL, ?, 'https://example.invalid/v1/chat/completions', 'openai', ?, ?, 1, 100)`,
			"__tierhint_src_"+itoa(tier), tier, `["`+model+`"]`)
		if err != nil {
			t.Fatalf("建测试源 tier=%d 失败：%v", tier, err)
		}
		return int(lastID)
	}
	src0 := mk(0)
	src2 := mk(2)
	// 清缓存，让新建的源立刻参与选源
	a.CacheClear("sources")
	defer func() {
		a.DB.Exec("DELETE FROM api_sources WHERE id IN (?,?)", src0, src2)
		a.CacheClear("sources")
	}()

	for _, tc := range []struct {
		tier    int
		wantAny bool
		why     string
	}{
		{0, true, "免费档有源"},
		{1, false, "中等档无源 → 必须为空"},
		{2, true, "高级档有源"},
		{3, false, "付费档无源"},
	} {
		tier := tc.tier
		got := a.SourceCandidates(model, nil, SelectCtx{
			KeyType: &keyType, TierMask: &mask, TierHint: &tier,
		})
		if tc.wantAny && len(got) == 0 {
			t.Errorf("tier=%d 应有候选源，实际 0 个（%s）", tc.tier, tc.why)
		}
		if !tc.wantAny && len(got) > 0 {
			t.Errorf("tier=%d 不应有候选源，实际 %d 个（%s）", tc.tier, len(got), tc.why)
		}
		// 所有返回的源必须匹配该档位 —— 这条是「硬约束」的核心
		for _, s := range got {
			if intOf(s, "tier") != tc.tier {
				t.Errorf("tier=%d 的候选中混入了 tier=%d 的源", tc.tier, intOf(s, "tier"))
			}
		}
		t.Logf("✓ tier=%d 候选 %d 个", tc.tier, len(got))
	}
}

// TestNoTierHintAllowsAll 不传 TierHint 时不按档位过滤（裸名/auto 场景）
//
// 同样自带测试数据：造两个不同档位的源，断言不传 TierHint 时两个都能被选到。
func TestNoTierHintAllowsAll(t *testing.T) {
	a := testApp(t)
	if a.DB == nil {
		t.Skip("no db")
	}
	keyType := 5
	mask := 15
	model := "__nohint_" + itoa(int(time.Now().UnixNano()%1e9))

	mk := func(tier int) int {
		_, lastID, err := a.DB.Exec(
			`INSERT INTO api_sources (user_id, name, base_url, protocol, tier, models, status, priority)
			 VALUES (NULL, ?, 'https://example.invalid/v1/chat/completions', 'openai', ?, ?, 1, 100)`,
			"__nohint_src_"+itoa(tier), tier, `["`+model+`"]`)
		if err != nil {
			t.Fatalf("建测试源 tier=%d 失败：%v", tier, err)
		}
		return int(lastID)
	}
	s1 := mk(0)
	s2 := mk(2)
	a.CacheClear("sources")
	defer func() {
		a.DB.Exec("DELETE FROM api_sources WHERE id IN (?,?)", s1, s2)
		a.CacheClear("sources")
	}()

	all := a.SourceCandidates(model, nil, SelectCtx{
		KeyType: &keyType, TierMask: &mask,
	})
	// 不传 TierHint：两个档位的源都应在候选里
	tiers := map[int]bool{}
	for _, s := range all {
		tiers[intOf(s, "tier")] = true
	}
	if !tiers[0] || !tiers[2] {
		t.Errorf("不传 TierHint 时应包含全部档位的源，实际档位集合 %v（候选 %d 个）",
			tiers, len(all))
	}
	t.Logf("✓ 无 TierHint 时候选 %d 个，覆盖档位 %v", len(all), tiers)
}
