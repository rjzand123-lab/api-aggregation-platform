// 源级认证失败冷却范围的回归测试（2026-12-04）。
//
// 线上问题：WorkBuddy（源 79）有 11 个账号，一把 key 返回 401 后整个源
// 被锁 30 分钟，请求全部落到 Trae（源 66）。这组测试锁住两条不变式：
//
//  1. 单账号失效 → 不冷却整源（只冷却该账号）
//  2. 全部账号都不可用 → 才冷却整源
package app

import "testing"

// TestShouldCoolSourceOnAuthFailureSingleKey 单账号 401 不得锁整源
func TestShouldCoolSourceOnAuthFailureSingleKey(t *testing.T) {
	keys := []map[string]any{{"id": 1}, {"id": 2}, {"id": 3}}
	unavailable := func(id int) bool { return id == 1 }

	if got := shouldCoolSourceOnAuthFailure(keys, unavailable); got {
		t.Fatal("只有一把 key 失效时不应冷却整个源")
	}
}

// TestShouldCoolSourceOnAuthFailureAllKeys 全部账号不可用才锁整源
func TestShouldCoolSourceOnAuthFailureAllKeys(t *testing.T) {
	keys := []map[string]any{{"id": 1}, {"id": 2}}
	unavailable := func(id int) bool { return true }

	if got := shouldCoolSourceOnAuthFailure(keys, unavailable); !got {
		t.Fatal("全部账号都不可用时应冷却整个源")
	}
}

// TestShouldCoolSourceOnAuthFailureNoKeys 没有独立账号时沿用旧行为
func TestShouldCoolSourceOnAuthFailureNoKeys(t *testing.T) {
	if got := shouldCoolSourceOnAuthFailure(nil, func(int) bool { return false }); !got {
		t.Fatal("源内没有独立账号时应沿用旧行为（锁源）")
	}
}

// TestSourceAuthFailureCoolsWholeSourceNilDB 无 DB 时保守返回 true
func TestSourceAuthFailureCoolsWholeSourceNilDB(t *testing.T) {
	a := &App{}
	if got := a.sourceAuthFailureCoolsWholeSource(map[string]any{"id": 79}); !got {
		t.Fatal("无 DB 时应保守返回 true")
	}
}

// TestEarliestRecovery 源级锁定时长必须取「最早恢复」的账号
func TestEarliestRecovery(t *testing.T) {
	keys := []map[string]any{{"id": 1}, {"id": 2}}

	// 只要有一个账号可用，就不应锁源
	if sec, all := earliestRecovery(keys, func(sk map[string]any) int {
		if intOf(sk, "id") == 1 {
			return 0
		}
		return 60
	}); all || sec != 0 {
		t.Fatalf("存在可用账号时不应锁源，得到 sec=%d all=%v", sec, all)
	}

	// 全部不可用：取最早恢复的剩余秒数，而不是固定 30 分钟
	if sec, all := earliestRecovery(keys, func(sk map[string]any) int {
		if intOf(sk, "id") == 1 {
			return 60
		}
		return 120
	}); !all || sec != 60 {
		t.Fatalf("应锁到最早恢复 60 秒，得到 sec=%d all=%v", sec, all)
	}

	// 空列表：没有可判定账号，不应锁源
	if sec, all := earliestRecovery(nil, func(map[string]any) int { return 1 }); all || sec != 0 {
		t.Fatalf("空列表不应锁源，得到 sec=%d all=%v", sec, all)
	}
}

// TestSourceEarliestRecoveryNilDB 无 DB 时安全返回「不锁源」
func TestSourceEarliestRecoveryNilDB(t *testing.T) {
	a := &App{}
	if sec, all := a.sourceEarliestRecovery(map[string]any{"id": 79}); all || sec != 0 {
		t.Fatalf("无 DB 时不应锁源，得到 sec=%d all=%v", sec, all)
	}
}

// TestKeyRecoveryRemainingNil 空账号安全返回 0
func TestKeyRecoveryRemainingNil(t *testing.T) {
	a := &App{}
	if got := a.keyRecoveryRemaining(nil, nil); got != 0 {
		t.Fatalf("空账号应返回 0，得到 %d", got)
	}
}

// TestQuotaCooldownForAccountNil 空账号不拦截
func TestQuotaCooldownForAccountNil(t *testing.T) {
	a := &App{}
	if active, _ := a.quotaCooldownForAccount(nil, nil); active {
		t.Fatal("空账号不应被额度冷却拦截")
	}
}
