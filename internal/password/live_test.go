package password

import (
	"testing"

	"aiapigo/internal/mydb"
)

// TestLiveAdminHashes 用真实库里的 admins.pass_hash 做结构识别
// （不验证明文——测试环境不知道密码，只确认算法能被正确解析）
func TestLiveAdminHashes(t *testing.T) {
	p := mydb.Open(mydb.Config{
		Host: "127.0.0.1", Port: 3306,
		User: "aiapi_yiqit_top", Pass: "19dc7d46f3f7081f09716af7a65bb883",
		DBName: "aiapi_yiqit_top", PoolSize: 2,
	})
	defer p.Close()
	rows, err := p.Query("SELECT id, username, pass_hash FROM admins")
	if err != nil {
		t.Fatalf("query: %v", err)
	}
	if len(rows) == 0 {
		t.Fatal("no admins found")
	}
	for _, r := range rows {
		h, _ := r["pass_hash"].(string)
		info, err := Identify(h)
		if err != nil {
			t.Fatalf("admin %v hash not identifiable: %v", r["username"], err)
		}
		t.Logf("admin=%v algo=%s needsUpgrade=%v", r["username"], info.Algo, info.NeedsUpgrade)
	}

	// users 表：全部存量哈希都必须可识别
	urows, err := p.Query("SELECT id, pass_hash FROM users")
	if err != nil {
		t.Fatalf("users query: %v", err)
	}
	for _, r := range urows {
		h, _ := r["pass_hash"].(string)
		if _, err := Identify(h); err != nil {
			t.Fatalf("user %v hash not identifiable: %v (hash prefix=%.10s)", r["id"], err, h)
		}
	}
	t.Logf("all %d user hashes identifiable", len(urows))
}
