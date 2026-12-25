// session_bindings 审计表读写测试：不执行 DDL，表缺失/DB 不可用一律跳过。
package app

import (
	"strings"
	"testing"
	"time"

	"aiapigo/internal/config"
	mydb "aiapigo/internal/mydb"
)

// sessionBindingTestApp 连真实 MySQL；表不存在就跳过（测试不建表）。
func sessionBindingTestApp(t *testing.T) *App {
	t.Helper()
	cfg, err := config.Load("../..")
	if err != nil {
		t.Skipf("读不到配置，跳过：%v", err)
	}
	pool := mydb.Open(mydb.Config{
		Host: cfg.DB.Host, Port: cfg.DB.Port,
		User: cfg.DB.User, Pass: cfg.DB.Pass, DBName: cfg.DB.Name,
		Timeout: 5 * time.Second, PoolSize: 4,
	})
	a := &App{DB: pool}
	if _, err := pool.Query("SELECT 1"); err != nil {
		t.Skipf("连不上 MySQL，跳过：%v", err)
	}
	if !a.tableExists(sessionBindingsTable) {
		t.Skipf("session_bindings 表不存在，跳过（请先跑一次服务迁移）")
	}
	return a
}

// cleanupBindings 删除本测试写入的会话行，避免污染真实审计数据。
func cleanupBindings(t *testing.T, a *App, sessionID string) {
	t.Helper()
	t.Cleanup(func() {
		if strings.TrimSpace(sessionID) == "" {
			return
		}
		a.DB.Exec("DELETE FROM `"+sessionBindingsTable+"` WHERE `session_id` = ?", sessionID)
	})
}

func TestSessionBindingStoreNilSafe(t *testing.T) {
	var nilApp *App
	nilApp.UpsertSessionBinding(SessionBindingRecord{SessionID: "s"})
	nilApp.InvalidateSessionBinding("s", "expired")
	if got := nilApp.ListSessionBindings(nil); got != nil {
		t.Fatalf("nil App 查询应返回 nil，实际 %v", got)
	}
	if got := nilApp.SessionBindingHistory("s"); got != nil {
		t.Fatalf("nil App 历史查询应返回 nil，实际 %v", got)
	}
	empty := &App{}
	empty.UpsertSessionBinding(SessionBindingRecord{SessionID: "s"})
	empty.InvalidateSessionBinding("s", "expired")
	// 空 session_id 不写
	empty.UpsertSessionBinding(SessionBindingRecord{SessionID: "   "})
}

func TestSessionBindingUpsertAndInvalidate(t *testing.T) {
	a := sessionBindingTestApp(t)
	sid := "ut_bind_" + Itoa(int(time.Now().UnixNano()%1000000000))
	cleanupBindings(t, a, sid)
	now := time.Now().Truncate(time.Second)
	row := SessionBindingRecord{
		SessionID: sid, ClientKeyID: 5, UserID: 9, ChannelID: 79,
		ProviderID: 3, AccountID: 741, AccountKey: "sk:741",
		UpstreamModel: "up-model", PublicModel: "pub-model",
		CapabilitySnapshotID: 12, CreatedAt: now, LastUsedAt: now,
		ExpiresAt: now.Add(30 * time.Minute), BindGeneration: 1,
	}
	a.UpsertSessionBinding(row)
	// 同一组合再次写入应更新而非新增
	row.BindGeneration = 2
	row.LastUsedAt = now.Add(time.Minute)
	a.UpsertSessionBinding(row)

	hist := a.SessionBindingHistory(sid)
	if len(hist) != 1 {
		t.Fatalf("同组合更新后应只有 1 行，实际 %d", len(hist))
	}
	got := hist[0]
	if intOf(got, "bind_generation") != 2 || intOf(got, "account_id") != 741 || intOf(got, "is_active") != 1 {
		t.Fatalf("更新结果不符：%v", got)
	}
	if _, hasCred := got["key_value"]; hasCred {
		t.Fatal("查询结果不得含凭据字段")
	}
	// 组合变化（换账号）→ 旧行失效 + 新行插入，历史共 2 行
	row2 := row
	row2.AccountID = 742
	row2.AccountKey = "sk:742"
	row2.InvalidatedReason = MigrateReasonKeyGone
	a.UpsertSessionBinding(row2)
	hist = a.SessionBindingHistory(sid)
	if len(hist) != 2 {
		t.Fatalf("迁移后应有 2 行历史，实际 %d", len(hist))
	}
	var oldRow, newRow map[string]any
	for _, r := range hist {
		if intOf(r, "account_id") == 741 {
			oldRow = r
		}
		if intOf(r, "account_id") == 742 {
			newRow = r
		}
	}
	if oldRow == nil || newRow == nil {
		t.Fatalf("历史缺行：%v", hist)
	}
	if intOf(oldRow, "is_active") != 0 || strOf(oldRow, "invalidated_reason") != MigrateReasonKeyGone {
		t.Fatalf("旧行应失效并记原因：%v", oldRow)
	}
	if intOf(newRow, "is_active") != 1 {
		t.Fatalf("新行应为活跃：%v", newRow)
	}

	// 失效接口：活跃行清零
	a.InvalidateSessionBinding(sid, MigrateReasonExpired)
	for _, r := range a.SessionBindingHistory(sid) {
		if intOf(r, "is_active") != 0 {
			t.Fatalf("失效后不应还有活跃行：%v", r)
		}
	}
}

func TestSessionBindingListFiltersAndLimit(t *testing.T) {
	a := sessionBindingTestApp(t)
	sid := "ut_list_" + Itoa(int(time.Now().UnixNano()%1000000000))
	cleanupBindings(t, a, sid)
	now := time.Now().Truncate(time.Second)
	a.UpsertSessionBinding(SessionBindingRecord{
		SessionID: sid, ClientKeyID: 11, ChannelID: 79, AccountID: 741,
		AccountKey: "sk:741", CreatedAt: now, LastUsedAt: now, ExpiresAt: now.Add(time.Hour),
		BindGeneration: 1,
	})
	rows := a.ListSessionBindings(map[string]any{"session_id": sid})
	if len(rows) != 1 {
		t.Fatalf("按 session_id 过滤应命中 1 行，实际 %d", len(rows))
	}
	if intOf(rows[0], "client_key_id") != 11 {
		t.Fatalf("过滤结果不符：%v", rows[0])
	}
	if got := a.ListSessionBindings(map[string]any{"session_id": sid, "is_active": 0}); len(got) != 0 {
		t.Fatalf("is_active=0 不应命中活跃行，实际 %d", len(got))
	}
	if got := a.ListSessionBindings(map[string]any{"session_id": sid, "limit": 1}); len(got) != 1 {
		t.Fatalf("limit=1 应最多 1 行，实际 %d", len(got))
	}
	// 非法/越界 limit 收敛到上限，不报错
	if got := a.ListSessionBindings(map[string]any{"session_id": sid, "limit": 100000}); len(got) > sessionBindingMaxLimit {
		t.Fatalf("limit 应被夹到上限，实际 %d", len(got))
	}
	if got := a.ListSessionBindings(map[string]any{"session_id": "no-such-session-xyz"}); len(got) != 0 {
		t.Fatalf("不存在的会话应返回空，实际 %d", len(got))
	}
}
