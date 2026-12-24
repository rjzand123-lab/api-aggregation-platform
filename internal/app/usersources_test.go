package app

import "testing"

// TestCountVisibleSources_UseUserSources 验证默认只数「自有 + 全局」，
// 打开「使用用户添加的账号」后用户自建源才进入可见/调度范围。
func TestCountVisibleSources_UseUserSources(t *testing.T) {
	all := []map[string]any{
		{"id": 1, "user_id": nil},
		{"id": 2, "user_id": int64(7)},
		{"id": 3, "user_id": int64(8)},
	}
	uid := 7
	if got := countVisibleSources(all, &uid, false); got != 2 {
		t.Fatalf("默认应只数全局源 + 本人源 = 2，实际 %d", got)
	}
	if got := countVisibleSources(all, &uid, true); got != 3 {
		t.Fatalf("开启后应数全部源 = 3，实际 %d", got)
	}
	if got := countVisibleSources(all, nil, false); got != 1 {
		t.Fatalf("平台默认应只数全局源 = 1，实际 %d", got)
	}
	if got := countVisibleSources(all, nil, true); got != 3 {
		t.Fatalf("平台开启后应数全部源 = 3，实际 %d", got)
	}
}

// TestSourceOwnerID 全局源返回 0，用户源返回归属用户 id。
func TestSourceOwnerID(t *testing.T) {
	if got := SourceOwnerID(map[string]any{"user_id": nil}); got != 0 {
		t.Fatalf("全局源应返回 0，实际 %d", got)
	}
	if got := SourceOwnerID(map[string]any{"user_id": int64(9)}); got != 9 {
		t.Fatalf("用户源应返回 9，实际 %d", got)
	}
}
