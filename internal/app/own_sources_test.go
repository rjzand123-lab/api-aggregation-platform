// 用户端「我的 API 源」越权泄露的回归测试。
//
// 事故：userSourcesList 用 SourcesForUser 返回「本人源 + 全部全局源」，
// 普通用户因此看到管理员后台配置的整套上游渠道（base_url / 真实模型名 /
// model_map / model_aliases）。这里锁死两条不变量：
//  1. OwnSources 只返回 user_id = 本人 的源，全局源（user_id IS NULL）绝不出现
//  2. 停用的自有源仍要返回（前端要能重新启用），不能被 status=1 过滤掉
package app

import "testing"

// TestOwnSourcesExcludesGlobal 全局源不得出现在用户自有源列表
func TestOwnSourcesExcludesGlobal(t *testing.T) {
	a := testApp(t)

	globals := 0
	for _, s := range a.SourcesEnabled() {
		if intPtrOf(s, "user_id") == nil {
			globals++
		}
	}
	if globals == 0 {
		t.Skip("库里没有全局源，无法验证排除逻辑")
	}

	// 取一个真实存在的用户 id
	urow, err := a.DB.QueryRow("SELECT id FROM users ORDER BY id LIMIT 1")
	if err != nil || urow == nil {
		t.Skip("库里没有用户")
	}
	uid := intOf(urow, "id")

	for _, s := range a.OwnSources(&uid) {
		suid := intPtrOf(s, "user_id")
		if suid == nil {
			t.Fatalf("OwnSources 返回了全局源 #%d(%s)：这正是越权泄露",
				intOf(s, "id"), strOf(s, "name"))
		}
		if *suid != uid {
			t.Fatalf("OwnSources 返回了别人的源 #%d（user_id=%d，请求者=%d）",
				intOf(s, "id"), *suid, uid)
		}
	}
}

// TestOwnSourcesNilUser 无用户语义（nil/0）一律空，不能退化成「全部源」
func TestOwnSourcesNilUser(t *testing.T) {
	a := testApp(t)
	if got := a.OwnSources(nil); len(got) != 0 {
		t.Fatalf("OwnSources(nil) 应返回空，实际 %d 条", len(got))
	}
	zero := 0
	if got := a.OwnSources(&zero); len(got) != 0 {
		t.Fatalf("OwnSources(0) 应返回空，实际 %d 条", len(got))
	}
}

// TestOwnSourcesIncludesDisabled 停用的自有源仍要列出（否则用户以为被删了）
func TestOwnSourcesIncludesDisabled(t *testing.T) {
	a := testApp(t)
	rows, err := a.DB.Query(
		"SELECT id, user_id FROM api_sources WHERE status = 0 AND user_id IS NOT NULL LIMIT 1")
	if err != nil || len(rows) == 0 {
		t.Skip("库里没有停用的自有源")
	}
	sid := intOf(rows[0], "id")
	uid := intOf(rows[0], "user_id")

	found := false
	for _, s := range a.OwnSources(&uid) {
		if intOf(s, "id") == sid {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("停用的自有源 #%d 未出现在 OwnSources 结果中（用户会以为源被删了）", sid)
	}
}
