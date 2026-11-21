package app

import (
	"testing"

	"aiapigo/internal/mydb"
)

// TestDBDownBehavior DB 不可达时不应 panic，应返回错误
func TestDBDownBehavior(t *testing.T) {
	a := testApp(t)
	bad := mydb.Open(mydb.Config{
		Host: "127.0.0.1", Port: 59998,
		User: "x", Pass: "x", DBName: "x",
		Timeout: 500 * 1e6, PoolSize: 2,
	})
	defer bad.Close()

	if _, err := bad.Query("SELECT 1"); err == nil {
		t.Fatal("应连接失败")
	} else {
		t.Logf("✓ DB 不可达时 Query 返回错误: %v", err)
	}

	realDB := a.DB
	a.DB = bad
	defer func() { a.DB = realDB }()
	a.l1.clear()

	// SourcesEnabled 应返回空而非 panic
	sources := a.SourcesEnabled()
	t.Logf("✓ DB 不可达时 SourcesEnabled 返回 %d 个源（不 panic）", len(sources))

	// 用户查询应返回错误
	if _, err := a.UserByID(1); err == nil {
		t.Error("DB 不可达时 UserByID 应返回错误")
	} else {
		t.Logf("✓ UserByID 返回错误: %v", err)
	}
}
