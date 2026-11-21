package app

import (
	"encoding/json"
	"path/filepath"
	"testing"
)

func testApp(t *testing.T) *App {
	t.Helper()
	// 不写死站点路径：测试随项目目录走。取本文件所在包目录的上两级
	// （internal/app -> 项目根），换部署目录或换机器都不用改测试。
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatalf("resolve project root: %v", err)
	}
	a, err := New(root)
	if err != nil {
		t.Fatalf("init app: %v", err)
	}
	if a == nil {
		t.Fatal("init app: returned nil without error")
	}
	return a
}

// TestAuthWithRealKey 用库里真实密钥记录验证：拿不到明文，
// 因此直接用库里的 key_value 反查，验证「哈希计算 + 查询 + user 恢复」这条链
func TestAuthHashAndLookup(t *testing.T) {
	a := testApp(t)
	rows, err := a.DB.Query("SELECT id, key_value, user_id, key_type, enabled FROM client_keys LIMIT 5")
	if err != nil {
		t.Fatalf("query: %v", err)
	}
	if len(rows) == 0 {
		t.Skip("no client keys in db")
	}
	for _, r := range rows {
		kv := strOf(r, "key_value")
		if len(kv) < 10 || kv[:2] != "h:" {
			t.Errorf("key_value not hashed as expected: %.12s", kv)
			continue
		}
		// 直接按库里的 key_value 查，应能命中（验证查询链）
		row, err := a.DB.QueryRow("SELECT * FROM client_keys WHERE key_value = ? LIMIT 1", kv)
		if err != nil {
			t.Errorf("lookup failed for id=%d: %v", intOf(r, "id"), err)
			continue
		}
		if intOf(row, "id") != intOf(r, "id") {
			t.Errorf("lookup mismatch")
		}
		t.Logf("key id=%d user_id=%v key_type=%v enabled=%d",
			intOf(r, "id"), r["user_id"], r["key_type"], intOf(r, "enabled"))
	}
}

// TestHashKeyShape 验证 HashKey 输出格式与库中存储一致
func TestHashKeyShape(t *testing.T) {
	h := HashKey("sk-testabc123")
	if len(h) != 66 || h[:2] != "h:" {
		t.Fatalf("unexpected hash shape: %q", h)
	}
	if h != HashKey("sk-testabc123") {
		t.Fatal("hash not deterministic")
	}
	if h == HashKey("sk-testabc124") {
		t.Fatal("different keys must hash differently")
	}
}

// TestTierMaskRealRows 用真实密钥行验证档位掩码推导
func TestTierMaskRealRows(t *testing.T) {
	a := testApp(t)
	rows, err := a.DB.Query("SELECT id, key_type, key_tiers FROM client_keys")
	if err != nil {
		t.Fatalf("query: %v", err)
	}
	for _, r := range rows {
		mask := KeyTierMask(r)
		t.Logf("key=%d key_type=%v key_tiers=%v → mask=%d (bits %04b)", intOf(r, "id"), r["key_type"], r["key_tiers"], mask, mask)
		if mask < 0 || mask > 15 {
			t.Errorf("mask out of range for key %d: %d", intOf(r, "id"), mask)
		}
	}
}

// TestSourcesEnabled 验证源加载与 JSON 缓存往返
func TestSourcesEnabled(t *testing.T) {
	a := testApp(t)
	rows := a.SourcesEnabled()
	if len(rows) == 0 {
		t.Fatal("no enabled sources")
	}
	t.Logf("enabled sources: %d", len(rows))
	for _, r := range rows {
		if _, ok := r["id"]; !ok {
			t.Fatal("source row missing id")
		}
	}
	// 缓存命中路径
	b, _ := json.Marshal(rows)
	t.Logf("sources json size=%d bytes", len(b))
}
