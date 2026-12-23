// 输出记账与自动暂停的落库回归测试（2026-12-07）。
//
// ## 这份测试防的是什么
//
// 输出防护的判据是「已用输出 ÷ 本份额度」，而合计池路径此前**从不写**
// token_used_out（那一列只在分项路径写过）。于是规则在占绝大多数的包上
// 完全不生效，而且没有任何报错——最典型的一类静默失效。
//
// 这里用真库打三条不变式：
//
//	① 合计池扣减必须把本次输出记进 token_used_out（否则防护无输入）
//	② 越过 1% 的那一次调用必须当场把 pause_state 置 1，并在结果里报告
//	③ 被暂停的批次不再参与后续扣减（否则「停了还在扣」）
//
// 连不上库就跳过：这三条都依赖事务与真实列。
package usergrant

import "testing"

// newPauseTestBatch 插一份只开 bit0 的合计池批次（额度 100 万，便于算百分比）
func newPauseTestBatch(t *testing.T, s *Store, limit int64) (int, int) {
	t.Helper()
	uid, bid := newConsumeTestBatch(t, s, limit, 1)
	return uid, bid
}

// readBatch 读回一份批次（断言落库结果用）
func readBatch(t *testing.T, s *Store, bid int) *Grant {
	t.Helper()
	row, err := s.DB.QueryRow(
		`SELECT id, user_id, tier_mask, token_limit, token_used, deduct_mode, expire_at, enabled, kind, remark,
		        token_limit_hit, token_limit_miss, token_limit_out,
		        token_used_hit, token_used_miss, token_used_out,
		        pause_state, pause_at, pause_reason, pause_base_out, suspicious, suspicious_at
		 FROM user_extra_grant_batches WHERE id = ?`, bid)
	if err != nil {
		t.Fatalf("读回批次失败: %v", err)
	}
	return grantFromRow(row)
}

// TestConsumeTierOutRecordsOutput 合计池扣减必须记输出
//
// 不记的后果不是「少一个指标」，而是整条防护规则没有输入：
// 分母（额度）有、分子（输出）永远是 0，判定恒为「没越线」。
func TestConsumeTierOutRecordsOutput(t *testing.T) {
	s := newConsumeTestStore(t)
	ensurePartsColumns(t, s)
	const limit = 1_000_000
	uid, bid := newPauseTestBatch(t, s, limit)

	res, err := s.ConsumeTierOut(uid, 5000, 0, 400)
	if err != nil {
		t.Fatalf("扣减失败: %v", err)
	}
	if res.Deducted != 5000 {
		t.Fatalf("应扣 5000，实际 %d", res.Deducted)
	}
	g := readBatch(t, s, bid)
	if g.TokenUsedOut != 400 {
		t.Fatalf("token_used_out 应记 400，实际 %d（防护规则将永远判为没越线）", g.TokenUsedOut)
	}
	if g.TokenUsed != 5000 {
		t.Fatalf("token_used 应记 5000，实际 %d", g.TokenUsed)
	}
	if g.Paused || g.Suspicious {
		t.Fatal("0.04% 输出不该触发任何防护状态")
	}
}

// TestConsumeTierOutPausesAtOnePercent 输出到 1% 当场暂停
//
// 额度 100 万 → 暂停线 10,000。用两次调用跨过它，验证「越线的那一次」
// 就完成落库（而不是下一次调用才发现）——差一次调用就是多送一份输出。
func TestConsumeTierOutPausesAtOnePercent(t *testing.T) {
	s := newConsumeTestStore(t)
	ensurePartsColumns(t, s)
	const limit = 1_000_000
	uid, bid := newPauseTestBatch(t, s, limit)

	// 第一次：7,000 输出（正好到可疑线 0.7%），不该暂停
	res, err := s.ConsumeTierOut(uid, 20_000, 0, 7_000)
	if err != nil {
		t.Fatalf("第一次扣减失败: %v", err)
	}
	if len(res.PausedBatches) != 0 {
		t.Fatalf("0.7%% 不该暂停，实际 %v", res.PausedBatches)
	}
	if len(res.SuspiciousBatches) != 1 || res.SuspiciousBatches[0] != bid {
		t.Fatalf("0.7%% 应标可疑并报告批次 id，实际 %v", res.SuspiciousBatches)
	}
	g := readBatch(t, s, bid)
	if !g.Suspicious || g.Paused {
		t.Fatalf("应只标可疑不暂停，实际 suspicious=%v paused=%v", g.Suspicious, g.Paused)
	}

	// 第二次：再 3,000 输出 → 累计 10,000 = 1%，当场暂停
	res, err = s.ConsumeTierOut(uid, 20_000, 0, 3_000)
	if err != nil {
		t.Fatalf("第二次扣减失败: %v", err)
	}
	if len(res.PausedBatches) != 1 || res.PausedBatches[0] != bid {
		t.Fatalf("1%% 应暂停并报告批次 id，实际 %v", res.PausedBatches)
	}
	g = readBatch(t, s, bid)
	if !g.Paused {
		t.Fatal("pause_state 必须已落库 1")
	}
	if g.PauseReason == "" || g.PauseAt == "" {
		t.Fatalf("暂停原因与时刻必须落库，实际 reason=%q at=%q", g.PauseReason, g.PauseAt)
	}
	if g.TokenUsed != 40_000 {
		t.Fatalf("额度本身不该被暂停影响，应记 40000，实际 %d", g.TokenUsed)
	}
}

// TestPausedBatchNoLongerConsumed 暂停后不再扣减
//
// 「停了还在扣」是最糟的组合：用户一个请求都发不出去，额度却在掉，
// 客诉时无法解释。Active() 排除暂停批次是唯一实现点。
func TestPausedBatchNoLongerConsumed(t *testing.T) {
	s := newConsumeTestStore(t)
	ensurePartsColumns(t, s)
	const limit = 1_000_000
	uid, bid := newPauseTestBatch(t, s, limit)

	if _, err := s.ConsumeTierOut(uid, 10_000, 0, 10_000); err != nil {
		t.Fatalf("扣减失败: %v", err)
	}
	if g := readBatch(t, s, bid); !g.Paused {
		t.Fatal("前置条件：应已被暂停")
	}
	before := readBatch(t, s, bid).TokenUsed

	res, err := s.ConsumeTierOut(uid, 5_000, 0, 1_000)
	if err != nil {
		t.Fatalf("暂停后的扣减不该报错: %v", err)
	}
	if res.Deducted != 0 || res.Leftover != 5_000 {
		t.Fatalf("暂停批次不该再被扣：deducted=%d leftover=%d", res.Deducted, res.Leftover)
	}
	if after := readBatch(t, s, bid).TokenUsed; after != before {
		t.Fatalf("暂停后 token_used 不该变化：%d → %d", before, after)
	}
}

// TestResumeBatchResetsBaseline 恢复后不会立刻再次越线
//
// 这是「点了恢复一刷新又暂停了」的回归用例：恢复把基线抬到当前已用输出，
// 用户获得一份新的 1% 预算。
func TestResumeBatchResetsBaseline(t *testing.T) {
	s := newConsumeTestStore(t)
	ensurePartsColumns(t, s)
	const limit = 1_000_000
	uid, bid := newPauseTestBatch(t, s, limit)

	if _, err := s.ConsumeTierOut(uid, 10_000, 0, 10_000); err != nil {
		t.Fatalf("扣减失败: %v", err)
	}
	if err := s.ResumeBatch(uid, bid); err != nil {
		t.Fatalf("恢复失败: %v", err)
	}
	g := readBatch(t, s, bid)
	if g.Paused || g.Suspicious {
		t.Fatalf("恢复后应清掉暂停与可疑，实际 paused=%v suspicious=%v", g.Paused, g.Suspicious)
	}
	if g.PauseBaseOut != g.TokenUsedOut {
		t.Fatalf("基线应抬到当前已用输出 %d，实际 %d", g.TokenUsedOut, g.PauseBaseOut)
	}
	// 恢复后立刻再跑同样的量：不该再次暂停（说明基线生效）
	res, err := s.ConsumeTierOut(uid, 100, 0, 100)
	if err != nil {
		t.Fatalf("恢复后扣减失败: %v", err)
	}
	if len(res.PausedBatches) != 0 {
		t.Fatalf("恢复后不该立刻再次暂停，实际 %v", res.PausedBatches)
	}
}
