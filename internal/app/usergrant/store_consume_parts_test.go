// 分项扣减的行为测试（2026-12-06）。
//
// 覆盖验收口径：
//
//	① 锚模型 1:1：三项各扣对应量
//	② 倍率 2 倍：扣减量翻倍
//	③ 历史包（三项全 0）：回落**旧口径 TokenPlanTokens**，额度不突变
//	④ 某分项不足：Leftover 正确反映，且不越界扣穿
//	⑤ Leftover/total 必须是**金额加权**比例（资损级，见第 ⑤ 条用例）
//
// 用真库跑：分项扣减的正确性完全落在「事务 + 行锁 + 三项上限条件」上，
// 纯函数测不到 SQL 条件是否写对（例如把 token_limit_out 写成
// token_limit_miss，纯函数测试照样全绿）。连不上库就跳过。
package usergrant

import (
	"testing"
	"time"
)

// 项目实测画像下的 1 亿原始 token 用量（命中 96.4% / 未命中 3.5% / 输出 0.5%）
//
// 刻意用**非基准成色**：基准成色（现为 93/6/1）下旧口径与等价总量恰好
// 都是 100 万，两种量纲无法区分，用它做历史包回归测试等于没测。
var profileUsage = PartUsage{Hit: 96_400_000, Miss: 3_500_000, Out: 500_000}

// oldTokenPlanTokens 旧口径（未命中 + 输出 + 缓存/10）
//
// 与 app.TokenPlanTokens 逐字同义。本包不能 import app（循环依赖），
// 所以测试里复刻一份**只用于断言**的实现；生产代码不重复实现，
// 而是由 app 层把结果作为 singleNeed 传进来。
func oldTokenPlanTokens(u PartUsage) int64 {
	return u.Miss + u.Out + u.Hit/10
}

// newPartsTestBatch 插一份分项批次，返回 userID
//
// parts 为零值即历史包（三项全 0，只填 token_limit）。
func newPartsTestBatch(t *testing.T, s *Store, limit int64, parts PartUsage, mask int) int {
	t.Helper()
	ensurePartsColumns(t, s)
	uid := 990000000 + int(time.Now().UnixNano()%1000000)
	_, _, err := s.DB.Exec(
		`INSERT INTO user_extra_grant_batches
		  (user_id, tier_mask, token_limit, token_used, deduct_mode, enabled, kind,
		   token_limit_hit, token_limit_miss, token_limit_out)
		 VALUES (?,?,?,0,1,1,'gift',?,?,?)`,
		uid, mask, limit, parts.Hit, parts.Miss, parts.Out)
	if err != nil {
		t.Fatalf("插入测试批次失败: %v", err)
	}
	t.Cleanup(func() {
		s.DB.Exec("DELETE FROM user_extra_grant_batches WHERE user_id = ?", uid)
	})
	return uid
}

// readParts 读回某用户唯一批次的 (三项已用, 单列已用)
func readParts(t *testing.T, s *Store, uid int) (PartUsage, int64) {
	t.Helper()
	row, err := s.DB.QueryRow(
		`SELECT token_used_hit, token_used_miss, token_used_out, token_used
		 FROM user_extra_grant_batches WHERE user_id = ?`, uid)
	if err != nil {
		t.Fatalf("读回批次失败: %v", err)
	}
	return PartUsage{
		Hit:  asInt64(row["token_used_hit"]),
		Miss: asInt64(row["token_used_miss"]),
		Out:  asInt64(row["token_used_out"]),
	}, asInt64(row["token_used"])
}

// 锚点用量：100 万原始 token，三项 90 万 / 8.5 万 / 1.5 万
//
// ## 为什么不跟着基准比例改（2026-12-06 口径重定后仍保持原值）
//
// 这个锚点验证的是「锚模型三项倍率都是 1 → 三项各扣对应量」，
// 即**倍率关系**，与基准比例取多少无关。曾试过把它改成 93/6/1，
// 结果连带两个依赖具体数字的测试（PartialReportsLeftover、
// DoublesWithMultiplier）一起红——它们断言的是 90/8.5/1.5 这套
// 固定用量下的扣减结果。
//
// 结论：比例是「商品标定」的事（见 planmultiplier_tier.go），
// 这里的固定用量只是测试夹具。改夹具不产生任何验证收益，只会引入噪声。
var anchorUsage = PartUsage{Hit: 900000, Miss: 85000, Out: 15000}

// TestConsumePartsAnchorOneToOne 锚模型 1:1：三项各扣对应量
func TestConsumePartsAnchorOneToOne(t *testing.T) {
	s := newConsumeTestStore(t)
	uid := newPartsTestBatch(t, s, 0, PartUsage{Hit: 9_000_000, Miss: 850_000, Out: 150_000}, 1)

	res, err := s.ConsumeParts(uid, anchorUsage, PartMultiplier{1, 1, 1}, 0, 0)
	if err != nil {
		t.Fatalf("扣减失败: %v", err)
	}
	used, total := readParts(t, s, uid)
	if used != anchorUsage {
		t.Fatalf("锚模型应三项原样扣：得到 %+v，期望 %+v", used, anchorUsage)
	}
	if !res.Matched {
		t.Error("有批次覆盖该档位时 Matched 必须为 true")
	}
	if total != anchorUsage.Sum() {
		t.Errorf("镜像 token_used 应为三项之和 %d，实际 %d", anchorUsage.Sum(), total)
	}
	if res.Leftover != 0 {
		t.Errorf("额度充足时不该有剩余量，实际 %d", res.Leftover)
	}
}

// TestConsumePartsDoublesWithMultiplier 倍率 2 倍：扣减量翻倍
func TestConsumePartsDoublesWithMultiplier(t *testing.T) {
	s := newConsumeTestStore(t)
	uid := newPartsTestBatch(t, s, 0, PartUsage{Hit: 9_000_000, Miss: 850_000, Out: 150_000}, 1)

	if _, err := s.ConsumeParts(uid, anchorUsage, PartMultiplier{2, 2, 2}, 0, 0); err != nil {
		t.Fatalf("扣减失败: %v", err)
	}
	used, _ := readParts(t, s, uid)
	want := PartUsage{Hit: 1_800_000, Miss: 170_000, Out: 30_000}
	if used != want {
		t.Fatalf("2 倍率应扣两倍：得到 %+v，期望 %+v", used, want)
	}
}

// TestConsumePartsLegacyMatchesOldTokenPlanTokens 历史包扣的量必须等于旧口径
//
// ## 这条用例是本次改造最容易出错的地方（我最初就写错了）
//
// 历史包的 token_limit 是按旧口径标定的。若按**等价总量**扣
// （金额加权，hit*0.05+miss*2.6+out*8.8）/0.398，实测画像下是 4603 万，
// 而旧口径只有 1364 万 —— 差 3.37 倍。用户会看到「额度数字没变，
// 但掉得快了 3 倍多」，运营无法解释。
//
// 这里刻意用非基准成色（真实画像），基准成色下两种口径恰好相等，
// 测不出这个 bug。
func TestConsumePartsLegacyMatchesOldTokenPlanTokens(t *testing.T) {
	s := newConsumeTestStore(t)
	need := oldTokenPlanTokens(profileUsage) // 350万 + 50万 + 964万 = 13,640,000
	if need != 13_640_000 {
		t.Fatalf("测试用例的旧口径值算错了：%d", need)
	}
	// 额度给足，确保能完整扣下 need
	uid := newPartsTestBatch(t, s, need*2, PartUsage{}, 1)

	res, err := s.ConsumeParts(uid, profileUsage, PartMultiplier{1, 1, 1}, need, 0)
	if err != nil {
		t.Fatalf("扣减失败: %v", err)
	}
	// 落库值：直接读库，独立于 res
	_, total := readParts(t, s, uid)
	if total != 13_640_000 {
		t.Fatalf("历史包应按旧口径扣 13640000，实际 %d（按等价总量扣会是 %d，快 3.37 倍）",
			total, EquivalentTokens(profileUsage))
	}
	// res 的两个字段也各用**独立算出的常量**断言，不从对方推导
	if res.Deducted != EquivalentTokens(profileUsage) {
		t.Errorf("全部被历史包覆盖时 Deducted 应等于等价总量 %d，实际 %d",
			EquivalentTokens(profileUsage), res.Deducted)
	}
	if res.Leftover != 0 {
		t.Errorf("额度充足时 Leftover 应为 0，实际 %d", res.Leftover)
	}
}

// TestConsumePartsLegacyExhaustsExactly 历史包额度正好用完，不得扣穿
func TestConsumePartsLegacyExhaustsExactly(t *testing.T) {
	s := newConsumeTestStore(t)
	need := oldTokenPlanTokens(profileUsage) // 13,640,000
	uid := newPartsTestBatch(t, s, need, PartUsage{}, 1)

	res, err := s.ConsumeParts(uid, profileUsage, PartMultiplier{1, 1, 1}, need, 0)
	if err != nil {
		t.Fatalf("扣减失败: %v", err)
	}
	_, total := readParts(t, s, uid)
	if total != 13_640_000 {
		t.Fatalf("额度应恰好扣满 13640000，实际 %d（超过即扣穿，不足即白送）", total)
	}
	// 额度正好够时不该产生任何未覆盖量（独立常量断言）
	if res.Leftover != 0 {
		t.Fatalf("额度正好够时 Leftover 应为 0，实际 %d", res.Leftover)
	}
	if res.Deducted != EquivalentTokens(profileUsage) {
		t.Fatalf("Deducted 应为等价总量 %d，实际 %d",
			EquivalentTokens(profileUsage), res.Deducted)
	}
}
