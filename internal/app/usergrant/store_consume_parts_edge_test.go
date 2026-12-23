// 分项扣减的边界用例（2026-12-06 从 store_consume_parts_test.go 拆出）。
//
// 拆分依据是职责：那边验「正常扣减的量对不对」，本文件验「扣不动的时候
// 行为对不对」——未覆盖档位、不限量批次抢量、Leftover 比例。这类用例
// 每次出错都是资损或客诉，单独成文件便于回归时一眼找齐。
package usergrant

import (
	"testing"
	"time"
)

// TestConsumePartsPartialReportsLeftover 某分项不足：Leftover 正确且不扣穿
func TestConsumePartsPartialReportsLeftover(t *testing.T) {
	s := newConsumeTestStore(t)
	// 命中额度只够 1/3，其余两项充足
	uid := newPartsTestBatch(t, s, 0, PartUsage{Hit: 300_000, Miss: 850_000, Out: 150_000}, 1)

	res, err := s.ConsumeParts(uid, anchorUsage, PartMultiplier{1, 1, 1}, 0, 0)
	if err != nil {
		t.Fatalf("扣减失败: %v", err)
	}
	used, _ := readParts(t, s, uid)
	if used.Hit != 300_000 {
		t.Fatalf("命中分项应扣到上限 300000，实际 %d（扣穿即资损）", used.Hit)
	}
	if used.Miss != 85000 || used.Out != 15000 {
		t.Errorf("其余两项应正常扣满：得到 %+v", used)
	}
	// Leftover 用金额加权口径：未扣完的命中量 600000 * 0.05 / 基准价
	//
	// ## 容差 ±1（2026-12-06 加）
	//
	// 两条路径的舍入次数不同：
	//   Leftover    = round(total) - round(deducted)   ← 两次舍入
	//   wantLeft    = round(剩余金额 / 基准价)          ← 一次舍入
	// 差 1 是浮点固有误差，不是逻辑错误。旧基准 0.398 恰好没触发，
	// 新基准 0.2905 触发了（103270 vs 103271）。
	//
	// 不改成「断言两条路径相等」：那等于把测试降级成同义反复。
	// 保留独立计算 + 容差，仍能抓住真正的量级错误（如口径写反差 27%）。
	wantLeft := EquivalentTokens(PartUsage{Hit: 600_000})
	if diff := res.Leftover - wantLeft; diff < -1 || diff > 1 {
		t.Errorf("Leftover 应为未扣完分项的等价总量 %d（容差 ±1），实际 %d", wantLeft, res.Leftover)
	}
	// 同量纲自证：Deducted + Leftover == EquivalentTokens(want)
	if want := EquivalentTokens(anchorUsage); res.Deducted+res.Leftover != want {
		t.Errorf("Deducted(%d) + Leftover(%d) 应等于应扣总量 %d",
			res.Deducted, res.Leftover, want)
	}
}

// TestConsumePartsLeftoverRatioIsAmountWeighted Leftover/total 必须是金额加权比例
//
// ## 为什么这条用例是资损级的
//
// app 层的用法是 ratio = Leftover/total，然后 part = charged × ratio，
// 把未覆盖部分按比例转成余额。charged 是**金额**，所以 ratio 必须是
// 「未覆盖部分占总**金额**的比例」。
//
// 若 total 用 token 个数和，而 Deducted 用金额加权，两个量纲相除，
// 比例会严重偏低：真实画像下只有输出 50 万未覆盖时，
//
//	按 token 个数：50万 / 1亿        = 0.50%
//	按金额加权：  4.40 元 / 18.32 元  = 24.02%
//
// 差 48 倍 —— 平台少收 97.9% 的应收款，而且不会报任何错。
//
// ## 分母必须独立算出，不能读被测对象的输出（2026-12-06 修）
//
// 初版写成 total := res.Deducted + res.Leftover 再拿它当分母，是**循环论证**：
// 若实现把 Deducted 与 Leftover 都按 token 个数口径算（只是比例恰好对上），
// 那条测试照样全绿。现在分母由 EquivalentTokens 独立算出，
// 与实现内部用的是同一组**公开常数**但不同的代码路径，能真正抓住量纲错误。
func TestConsumePartsLeftoverRatioIsAmountWeighted(t *testing.T) {
	s := newConsumeTestStore(t)
	// 分项包输出额度极小（1 token），命中与未命中充足。
	//
	// 不能把 Out 设成 0：0 额度按「无额度」处理 → 该批次一进来就算用尽
	// （PolicyAnyPart），会被 Active() 剔除，压根走不到扣减。
	// 这里要构造的是「输出只扣得动 1，其余 499999 没被覆盖」。
	uid := newPartsTestBatch(t, s, 0,
		PartUsage{Hit: 96_400_000, Miss: 3_500_000, Out: 1}, 1)

	res, err := s.ConsumeParts(uid, profileUsage, PartMultiplier{1, 1, 1}, 0, 0)
	if err != nil {
		t.Fatalf("扣减失败: %v", err)
	}
	if res.Deducted <= 0 {
		t.Fatalf("命中与未命中应被扣掉，Deducted=%d", res.Deducted)
	}
	// 期望分母 = 本次用量按倍率折算后的金额加权等价总量。
	// 这是**独立算出**的，不读 res 的任何字段。
	wantTotal := EquivalentTokens(profileUsage.Scaled(PartMultiplier{1, 1, 1}))
	if got := res.Deducted + res.Leftover; got != wantTotal {
		t.Fatalf("Deducted+Leftover = %d，应等于金额加权等价总量 %d "+
			"（总量不守恒说明 Deducted 或 Leftover 有一个算错了）", got, wantTotal)
	}
	ratio := float64(res.Leftover) / float64(wantTotal)

	// 期望：只有输出 50 万未覆盖 → 金额占比 24.02%
	const wantRatio = 0.2402
	if diff := ratio - wantRatio; diff > 0.01 || diff < -0.01 {
		t.Fatalf("Leftover/total 应为金额加权比例 %.4f（±1%%），实际 %.4f "+
			"（若约等于 0.005 说明用了 token 个数口径，会少收 97.9%% 金额）",
			wantRatio, ratio)
	}
	// 明确排除「按 token 个数」的结果
	if ratio > 0.004 && ratio < 0.006 {
		t.Fatalf("Leftover/total=%.4f 正是按 token 个数算出的 0.50%%，这是资损口径", ratio)
	}
}

// TestConsumePartsOutExhaustionOnlyAffectsThatOneCall 输出超额的 Leftover 只发生在耗尽那一次
//
// ## 这条用例钉住「用完即停」的确切表现（2026-12-06）
//
// 场景：分项包 Out 只剩 1，用户这一次实际用了 500000 个输出 token。
//
//	第 1 次调用：Out 只扣得动 1，剩 499999 落进 Leftover
//	             → 扣完后 Out 剩余 = 0
//	第 2 次调用：PolicyAnyPart 下 Exhausted()=true → 该批被 Active() 剔除
//	             → 若用户只有这一份包，ConsumeParts 直接报 Matched=false、
//	               Leftover=全量（不再有「部分扣减」）
//
// 再往后：app.BillingGate 走 PickBillingChannel，HasUsableTokenPlan 为 false，
// 于是 GrantExhaustStop=true 的密钥直接 402 grant_exhausted_stopped；
// 只有用户显式把开关改成「继续扣余额」才会落到余额通道。
//
// 也就是说：**超额部分只有耗尽的那一次会按比例转余额**，
// 之后是「拒绝」而不是「持续按比例扣余额」。这正是「用完即停」的语义。
func TestConsumePartsOutExhaustionOnlyAffectsThatOneCall(t *testing.T) {
	s := newConsumeTestStore(t)
	uid := newPartsTestBatch(t, s, 0,
		PartUsage{Hit: 96_400_000, Miss: 3_500_000, Out: 1}, 1)

	// 第 1 次：部分扣减，Leftover > 0
	first, err := s.ConsumeParts(uid, profileUsage, PartMultiplier{1, 1, 1}, 0, 0)
	if err != nil {
		t.Fatalf("第 1 次扣减失败: %v", err)
	}
	if first.Leftover <= 0 {
		t.Fatalf("第 1 次应有未覆盖量，实际 Leftover=%d", first.Leftover)
	}
	// 扣完后该批次必须被判定为用尽（Out 分项归零）
	g := grantFromRow(mustRow(t, s, uid))
	if !g.Exhausted() {
		t.Fatal("输出额度扣完后该批次必须判为用尽，否则会继续放行超额输出")
	}

	// 第 2 次：该批已不在 Active()，报「一份都没匹配上」
	second, err := s.ConsumeParts(uid, profileUsage, PartMultiplier{1, 1, 1}, 0, 0)
	if err != nil {
		t.Fatalf("第 2 次扣减失败: %v", err)
	}
	if second.Matched {
		t.Fatal("已用尽的批次不该再被匹配到（Matched 必须为 false）")
	}
	if second.Deducted != 0 {
		t.Fatalf("已用尽的批次不该再扣任何量，实际 Deducted=%d", second.Deducted)
	}
	// 第 2 次是「全部未覆盖」，而不是「部分未覆盖」—— 这正是用完即停的表现
	wantTotal := EquivalentTokens(profileUsage)
	if second.Leftover != wantTotal {
		t.Fatalf("第 2 次应报全部未覆盖 %d，实际 %d", wantTotal, second.Leftover)
	}
}

// mustRow 读回某用户唯一批次的行（测试辅助）
func mustRow(t *testing.T, s *Store, uid int) map[string]any {
	t.Helper()
	row, err := s.DB.QueryRow(
		`SELECT id, user_id, tier_mask, token_limit, token_used, deduct_mode, expire_at, enabled, kind, remark,
		        token_limit_hit, token_limit_miss, token_limit_out,
		        token_used_hit, token_used_miss, token_used_out
		 FROM user_extra_grant_batches WHERE user_id = ?`, uid)
	if err != nil {
		t.Fatalf("读回批次失败: %v", err)
	}
	return row
}
// TestConsumePartsUncoveredTier 档位没被覆盖时不扣任何包
func TestConsumePartsUncoveredTier(t *testing.T) {
	s := newConsumeTestStore(t)
	uid := newPartsTestBatch(t, s, 0, PartUsage{Hit: 9_000_000, Miss: 850_000, Out: 150_000}, 1)

	res, err := s.ConsumeParts(uid, anchorUsage, PartMultiplier{1, 1, 1}, 0, 2)
	if err != nil {
		t.Fatalf("扣减失败: %v", err)
	}
	if res.Matched || res.Deducted != 0 {
		t.Errorf("没有批次覆盖 bit2 时不该扣任何包：%+v", res)
	}
	if res.Leftover != EquivalentTokens(anchorUsage) {
		t.Errorf("全部用量都应报告为未覆盖，实际 %d", res.Leftover)
	}
}

// TestConsumePartsUnlimitedBatchGoesLast 不限量批次排在最后，不抢有限包的量
//
// 不限量历史包的 Exhausted() 恒 false，会永远留在 Active() 里。若它排在
// 前面，本次用量会被它整份吃掉，有限包永远扣不到 —— 等于「谁不限量谁就
// 永远不被消耗」，与 FIFO「先到期的先用完」相反，也让有限包到期作废变白送。
func TestConsumePartsUnlimitedBatchGoesLast(t *testing.T) {
	s := newConsumeTestStore(t)
	ensurePartsColumns(t, s)
	uid := 990000000 + int(time.Now().UnixNano()%1000000)
	t.Cleanup(func() {
		s.DB.Exec("DELETE FROM user_extra_grant_batches WHERE user_id = ?", uid)
	})
	// 先插不限量包（id 更小，FIFO 排前面），再插有限包
	if _, _, err := s.DB.Exec(
		`INSERT INTO user_extra_grant_batches
		  (user_id, tier_mask, token_limit, token_used, deduct_mode, enabled, kind)
		 VALUES (?,1,0,0,1,1,'gift')`, uid); err != nil {
		t.Fatalf("插入不限量包失败: %v", err)
	}
	if _, _, err := s.DB.Exec(
		`INSERT INTO user_extra_grant_batches
		  (user_id, tier_mask, token_limit, token_used, deduct_mode, enabled, kind,
		   token_limit_hit, token_limit_miss, token_limit_out)
		 VALUES (?,1,0,0,1,1,'gift',?,?,?)`,
		uid, int64(9_000_000), int64(850_000), int64(150_000)); err != nil {
		t.Fatalf("插入分项包失败: %v", err)
	}

	if _, err := s.ConsumeParts(uid, anchorUsage, PartMultiplier{1, 1, 1}, 0, 0); err != nil {
		t.Fatalf("扣减失败: %v", err)
	}
	// 分项包必须被扣到，不限量包不该抢走它
	row, err := s.DB.QueryRow(
		`SELECT token_used_hit FROM user_extra_grant_batches
		 WHERE user_id = ? AND token_limit_hit > 0`, uid)
	if err != nil {
		t.Fatalf("读回分项包失败: %v", err)
	}
	if got := asInt64(row["token_used_hit"]); got != anchorUsage.Hit {
		t.Fatalf("分项包应被扣满 %d，实际 %d（说明不限量包排在了前面抢走用量）",
			anchorUsage.Hit, got)
	}
}
