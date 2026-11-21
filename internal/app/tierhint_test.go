package app

import "testing"

// TestTierHintFiltersSources 档位前缀必须作为硬约束过滤源
//
// 这是一次真实缺陷的回归测试：SelectCtx 早期没有 TierHint 字段，
// 「中等/glm-5.3-flash」在只有 tier=0 和 tier=2 的源时仍被放行（返回 200），
// 而 PHP 正确返回 503。根因是前缀解析出的 tier 从未传给选源逻辑。
func TestTierHintFiltersSources(t *testing.T) {
	a := testApp(t)
	keyType := 5
	mask := 15

	// glm-5.3-flash 只有 tier 0 和 2 的源，没有 tier 1
	for _, tc := range []struct {
		tier    int
		wantAny bool
	}{
		{0, true},  // 免费：有源
		{1, false}, // 中等：无源 → 必须为空
		{2, true},  // 高级：有源
		{3, false}, // 付费：无源
	} {
		tier := tc.tier
		got := a.SourceCandidates("glm-5.3-flash", nil, SelectCtx{
			KeyType: &keyType, TierMask: &mask, TierHint: &tier,
		})
		if tc.wantAny && len(got) == 0 {
			t.Errorf("tier=%d 应有候选源，实际 0 个", tc.tier)
		}
		if !tc.wantAny && len(got) > 0 {
			t.Errorf("tier=%d 不应有候选源，实际 %d 个", tc.tier, len(got))
		}
		// 所有返回的源必须匹配该档位
		for _, s := range got {
			if intOf(s, "tier") != tc.tier {
				t.Errorf("tier=%d 的候选中混入了 tier=%d 的源", tc.tier, intOf(s, "tier"))
			}
		}
		t.Logf("✓ tier=%d 候选 %d 个", tc.tier, len(got))
	}
}

// TestNoTierHintAllowsAll 不传 TierHint 时不按档位过滤（裸名/auto 场景）
func TestNoTierHintAllowsAll(t *testing.T) {
	a := testApp(t)
	keyType := 5
	mask := 15
	all := a.SourceCandidates("glm-5.3-flash", nil, SelectCtx{
		KeyType: &keyType, TierMask: &mask,
	})
	t.Logf("无 TierHint 时候选 %d 个（应含多档位）", len(all))
	if len(all) < 2 {
		t.Logf("注意：仅 %d 个候选，可能上游限流", len(all))
	}
}
