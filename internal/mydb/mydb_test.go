package mydb

import (
	"fmt"
	"testing"
	"time"
)

const (
	testHost = "127.0.0.1"
	testPort = 3306
	testUser = "aiapi_yiqit_top"
	testPass = "19dc7d46f3f7081f09716af7a65bb883"
	testDB   = "aiapi_yiqit_top"
)

func testPool(t *testing.T) *Pool {
	t.Helper()
	p := Open(Config{
		Host: testHost, Port: testPort,
		User: testUser, Pass: testPass, DBName: testDB,
		Timeout: 5 * time.Second, PoolSize: 4,
	})
	t.Cleanup(p.Close)
	return p
}

// TestConnect 验证握手 + 认证 + SET NAMES
func TestConnect(t *testing.T) {
	p := testPool(t)
	rows, err := p.Query("SELECT 1 AS one")
	if err != nil {
		t.Fatalf("query failed: %v", err)
	}
	if len(rows) != 1 {
		t.Fatalf("want 1 row, got %d", len(rows))
	}
	if got, _ := rows[0]["one"].(int64); got != 1 {
		t.Fatalf("want one=1, got %#v", rows[0]["one"])
	}
}

// TestServerVersion 验证服务端版本可读
func TestServerVersion(t *testing.T) {
	p := testPool(t)
	rows, err := p.Query("SELECT VERSION() AS v")
	if err != nil {
		t.Fatalf("query failed: %v", err)
	}
	t.Logf("server version: %v", rows[0]["v"])
}

// TestSchemaMatches 验证能从真实库读出 22 张表
func TestSchemaMatches(t *testing.T) {
	p := testPool(t)
	rows, err := p.Query("SELECT table_name AS t FROM information_schema.tables WHERE table_schema = DATABASE() ORDER BY table_name")
	if err != nil {
		t.Fatalf("query failed: %v", err)
	}
	if len(rows) != 22 {
		t.Fatalf("want 22 tables, got %d", len(rows))
	}
	names := make([]string, 0, len(rows))
	for _, r := range rows {
		names = append(names, fmt.Sprint(r["t"]))
	}
	t.Logf("tables: %v", names)
}

// TestTypes 验证类型还原与 PHP PDO 原生类型对齐
func TestTypes(t *testing.T) {
	p := testPool(t)
	rows, err := p.Query("SELECT CAST(123 AS SIGNED) i, CAST(1.5 AS DECIMAL(10,2)) d, 'abc' s, NULL n")
	if err != nil {
		t.Fatalf("query failed: %v", err)
	}
	r := rows[0]
	if _, ok := r["i"].(int64); !ok {
		t.Errorf("int should be int64, got %T", r["i"])
	}
	if _, ok := r["d"].(string); !ok {
		t.Errorf("decimal should be string, got %T", r["d"])
	}
	if r["s"] != "abc" {
		t.Errorf("string mismatch: %#v", r["s"])
	}
	if r["n"] != nil {
		t.Errorf("null should be nil, got %#v", r["n"])
	}
}

// TestUTF8 验证中文与 emoji 往返正确（utf8mb4）
func TestUTF8(t *testing.T) {
	p := testPool(t)
	const s = "中文测试🎉"
	rows, err := p.Query("SELECT ? AS s", s)
	if err != nil {
		t.Fatalf("query failed: %v", err)
	}
	if rows[0]["s"] != s {
		t.Fatalf("utf8 mismatch: %#v", rows[0]["s"])
	}
}

// TestEscape 验证注入转义
func TestEscape(t *testing.T) {
	p := testPool(t)
	evil := "' OR '1'='1"
	rows, err := p.Query("SELECT ? AS s", evil)
	if err != nil {
		t.Fatalf("query failed: %v", err)
	}
	if rows[0]["s"] != evil {
		t.Fatalf("escape mismatch: %#v", rows[0]["s"])
	}
	// 确认整表未被注入拖出
	rows, err = p.Query("SELECT COUNT(*) c FROM settings WHERE skey = ?", evil)
	if err != nil {
		t.Fatalf("query failed: %v", err)
	}
	if c, _ := rows[0]["c"].(int64); c != 0 {
		t.Fatalf("injection succeeded?! count=%d", c)
	}
}

// TestPoolConcurrent 验证连接池并发安全
func TestPoolConcurrent(t *testing.T) {
	p := testPool(t)
	const n = 20
	done := make(chan error, n)
	for i := 0; i < n; i++ {
		go func() {
			_, err := p.Query("SELECT SLEEP(0.01) AS s")
			done <- err
		}()
	}
	for i := 0; i < n; i++ {
		if err := <-done; err != nil {
			t.Fatalf("concurrent query failed: %v", err)
		}
	}
}
