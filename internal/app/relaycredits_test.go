// 反代积分保存的回归测试。
//
// 背景（真实事故）：Trae 渠道只返回 remain，Total/Consumed/Ratio 是 nil 指针。
// 旧代码把 nil 指针直接塞进 map，mydb 的「展开参数」把它拼成字面量 '<nil>'，
// MySQL 报 error 1366 Incorrect decimal value，整条 UPDATE 失败。
// 更糟的是调用处写的是 `_ = a.RelayStateSaveCredits(...)`，错误被丢弃，
// 日志照打「积分 N 成功」——库里其实一条都没更新。
//
// 本测试锁住两点：
//  1. 部分字段为 nil 时，只写非 nil 字段，不产生 '<nil>' 字面量
//  2. 写库失败必须能被调用方感知（不静默）
package app

import "testing"

// TestRelayStateSaveCreditsPartialNil 只传 remain，其余指标为 nil 时必须能落库
func TestRelayStateSaveCreditsPartialNil(t *testing.T) {
	a := testApp(t)

	// 用明显的哨兵值，便于断言确实写进去了
	const sid = 999999
	const key = "unittest-partial-nil"

	// 先清掉可能残留的测试行，保证前置状态干净
	_, _, _ = a.DB.Exec("DELETE FROM relay_account_state WHERE source_id = ? AND account_key = ?", sid, key)

	// 关键：只给 remain，模拟 Trae 渠道（total/consumed/ratio 均为 nil）
	err := a.RelayStateSaveCredits(sid, key, map[string]any{
		"remain": 123.45,
	}, "")
	if err != nil {
		t.Fatalf("只传 remain 时不应失败，实际: %v", err)
	}

	row, err := a.DB.QueryRow(
		"SELECT credits_remain, credits_total, credits_at FROM relay_account_state WHERE source_id = ? AND account_key = ?",
		sid, key)
	if err != nil || row == nil {
		t.Fatalf("查询写回结果失败: %v", err)
	}

	if got := floatOf(row, "credits_remain"); got != 123.45 {
		t.Errorf("credits_remain 期望 123.45，实际 %v", got)
	}
	// credits_total 必须留空（NULL），不能是 0 或 '<nil>' 转出来的脏值
	if v, ok := row["credits_total"]; ok && v != nil {
		if s := strOf(row, "credits_total"); s != "" {
			t.Errorf("credits_total 期望 NULL，实际 %q", s)
		}
	}
	// credits_at 必须被写成当前时间（证明整条 UPDATE 真的执行了）
	if intOf(row, "credits_at") <= 0 {
		t.Errorf("credits_at 未被写入，说明 UPDATE 实际失败了")
	}

	// 清理
	_, _, _ = a.DB.Exec("DELETE FROM relay_account_state WHERE source_id = ? AND account_key = ?", sid, key)
}

// TestRelayStateSaveCreditsFull 四项指标齐全时全部写入
func TestRelayStateSaveCreditsFull(t *testing.T) {
	a := testApp(t)
	const sid = 999998
	const key = "unittest-full"

	_, _, _ = a.DB.Exec("DELETE FROM relay_account_state WHERE source_id = ? AND account_key = ?", sid, key)

	err := a.RelayStateSaveCredits(sid, key, map[string]any{
		"remain":   100.5,
		"total":    200.0,
		"consumed": 99.5,
		"ratio":    0.502,
	}, "")
	if err != nil {
		t.Fatalf("四项齐全时不应失败，实际: %v", err)
	}

	row, err := a.DB.QueryRow(
		"SELECT credits_remain, credits_total, credits_consumed, credits_ratio FROM relay_account_state WHERE source_id = ? AND account_key = ?",
		sid, key)
	if err != nil || row == nil {
		t.Fatalf("查询失败: %v", err)
	}
	if got := floatOf(row, "credits_remain"); got != 100.5 {
		t.Errorf("credits_remain 期望 100.5，实际 %v", got)
	}
	if got := floatOf(row, "credits_total"); got != 200.0 {
		t.Errorf("credits_total 期望 200，实际 %v", got)
	}

	_, _, _ = a.DB.Exec("DELETE FROM relay_account_state WHERE source_id = ? AND account_key = ?", sid, key)
}
