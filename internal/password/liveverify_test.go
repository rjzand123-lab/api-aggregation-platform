package password

import (
	"os"
	"testing"

	"aiapigo/internal/mydb"
)

// TestLiveVerifyRealPassword 用真实库 + 环境变量里的明文验证登录链路
// 未设 TEST_ADMIN_PASS 时跳过（不在代码里硬编码密码）
func TestLiveVerifyRealPassword(t *testing.T) {
	plain := os.Getenv("TEST_ADMIN_PASS")
	if plain == "" {
		t.Skip("TEST_ADMIN_PASS not set; skipping real-password verification")
	}
	p := mydb.Open(mydb.Config{
		Host: "127.0.0.1", Port: 3306,
		User: "aiapi_yiqit_top", Pass: "19dc7d46f3f7081f09716af7a65bb883",
		DBName: "aiapi_yiqit_top", PoolSize: 2,
	})
	defer p.Close()
	rows, err := p.Query("SELECT username, pass_hash FROM admins LIMIT 1")
	if err != nil || len(rows) == 0 {
		t.Fatalf("query: %v", err)
	}
	h := rows[0]["pass_hash"].(string)
	ok, err := Verify(plain, h)
	if err != nil {
		t.Fatalf("verify error: %v", err)
	}
	if !ok {
		t.Fatalf("real admin password rejected by Go implementation")
	}
	t.Logf("✓ real admin %v password verified by Go", rows[0]["username"])
}
