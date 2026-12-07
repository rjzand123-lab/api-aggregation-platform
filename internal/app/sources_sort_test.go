// 候选源排序的回归测试（2026-12-07 重写排序口径）。
//
// 需求方原话：「每一个等级里面按各自的优先级去调用，假如多个源同为
// 同一个优先级，就在这几个源之间随机调用」。
//
// 这组测试锁住四条不变式：
//  1. 同档内只按 priority 升序（免费标记与测速不再参与）
//  2. priority 相同的源**等概率随机**，不是永远取 id 最小的
//  3. 额度包解锁的档位整体排在密钥绑定档位之前
//  4. 额度包组内档位高的先（先消耗高档包）
package app

import (
	"testing"
)

// srcRow 构造一个最小可排序的源行
func srcRow(id, tier, priority int) map[string]any {
	return map[string]any{"id": id, "tier": tier, "priority": priority}
}

// TestSourceCandidatesSortByPriority 同档内按 priority 升序，与 id 无关
func TestSourceCandidatesSortByPriority(t *testing.T) {
	a := &App{}
	// id 顺序与 priority 顺序刻意相反：若实现退化成按 id 排，本用例会失败
	cands := []map[string]any{
		srcRow(1, 3, 30),
		srcRow(2, 3, 10),
		srcRow(3, 3, 20),
	}
	got := a.SourceCandidatesSort(cands, "m", 0)
	want := []int{2, 3, 1}
	for i, id := range want {
		if intOf(got[i], "id") != id {
			t.Fatalf("第 %d 位应为 id=%d，实际 id=%d（顺序 %v）", i, id, intOf(got[i], "id"), idsOf(got))
		}
	}
}

// TestSourceCandidatesSortIgnoresFreeFlag 免费标记不再影响选源
//
// 旧口径是「免费优先 → 测速 → priority」，本次明确删除：优先级是管理员
// 主动表达的意思，不该被 model_meta 里的免费标记覆盖。这里没有 DB，
// ModelMetaAll 返回空表，恰好等价于「所有源都没有免费/测速信息」——
// 于是旧实现与新实现都会按 priority 排，无法区分。
// 因此本用例额外断言「不 panic 且按 priority 排」，作为回归护栏。
func TestSourceCandidatesSortIgnoresFreeFlag(t *testing.T) {
	a := &App{}
	cands := []map[string]any{
		srcRow(5, 0, 2),
		srcRow(6, 0, 1),
	}
	got := a.SourceCandidatesSort(cands, "m", 0)
	if intOf(got[0], "id") != 6 {
		t.Fatalf("priority=1 的源应排第一，实际 %v", idsOf(got))
	}
}

// TestSourceCandidatesSortRandomOnSamePriority 同优先级等概率随机
//
// 判据：跑 2000 轮，两个源都必须出现过，且各自占比在 30%~70% 之间。
// 区间放得很宽——本用例要证明的是「不是永远取同一个」，而不是校验
// 随机数质量；过窄的区间会在 CI 上偶发失败。
func TestSourceCandidatesSortRandomOnSamePriority(t *testing.T) {
	a := &App{}
	const rounds = 2000
	count := map[int]int{}
	for i := 0; i < rounds; i++ {
		cands := []map[string]any{
			srcRow(11, 3, 1),
			srcRow(12, 3, 1),
		}
		got := a.SourceCandidatesSort(cands, "m", 0)
		count[intOf(got[0], "id")]++
	}
	if len(count) != 2 {
		t.Fatalf("同优先级的两个源都必须被选中过，实际只有 %v", count)
	}
	for id, n := range count {
		ratio := float64(n) / rounds
		if ratio < 0.3 || ratio > 0.7 {
			t.Fatalf("源 %d 占比 %.2f，超出 0.3~0.7 的合理区间（%v）", id, ratio, count)
		}
	}
}

// TestSourceCandidatesSortExtraGroupFirst 额度包解锁档位整体优先
func TestSourceCandidatesSortExtraGroupFirst(t *testing.T) {
	a := &App{}
	// 密钥绑定档是 3（最高），额度包解锁档是 1（中级）。
	// 按「额度优先」口径，中级档必须排在最高档之前。
	cands := []map[string]any{
		srcRow(1, 3, 1),
		srcRow(2, 1, 99),
	}
	extraMask := 1 << 1 // 只有 bit1 来自额度包
	got := a.SourceCandidatesSort(cands, "m", extraMask)
	if intOf(got[0], "id") != 2 {
		t.Fatalf("额度包解锁的源必须排第一，实际 %v", idsOf(got))
	}
}

// TestSourceCandidatesSortExtraHigherTierFirst 额度包组内高档先消耗
func TestSourceCandidatesSortExtraHigherTierFirst(t *testing.T) {
	a := &App{}
	// 两档都由额度包解锁（bit1 与 bit2），密钥本身绑定初级。
	// 高档包应先被消耗，否则小额低档包会一直排在后面用不掉。
	cands := []map[string]any{
		srcRow(1, 1, 1),
		srcRow(2, 2, 1),
	}
	extraMask := 1<<1 | 1<<2
	got := a.SourceCandidatesSort(cands, "m", extraMask)
	if intOf(got[0], "tier") != 2 {
		t.Fatalf("额度包组内应先取高档（tier=2），实际 %v", tiersOf(got))
	}
}

// TestSourceCandidatesSortNoExtraKeepsBoundTier 无额度时全部归入绑定组
func TestSourceCandidatesSortNoExtraKeepsBoundTier(t *testing.T) {
	a := &App{}
	cands := []map[string]any{
		srcRow(1, 2, 5),
		srcRow(2, 2, 1),
	}
	got := a.SourceCandidatesSort(cands, "m", 0)
	if intOf(got[0], "id") != 2 {
		t.Fatalf("无额度包时应纯按 priority 排，实际 %v", idsOf(got))
	}
}

func idsOf(list []map[string]any) []int {
	out := make([]int, 0, len(list))
	for _, s := range list {
		out = append(out, intOf(s, "id"))
	}
	return out
}

func tiersOf(list []map[string]any) []int {
	out := make([]int, 0, len(list))
	for _, s := range list {
		out = append(out, intOf(s, "tier"))
	}
	return out
}
