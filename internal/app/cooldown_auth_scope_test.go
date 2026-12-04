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
