// 阶段 7 T7.14：签名 nonce 防重放（DB used_nonces）与时间窗的单元测试。
//
// 不依赖真实 MySQL：ConsumeNonce 的「不可用/格式非法」在无 DB 时即可断言；
// 主键冲突判定用 mydb.Err{Code:1062}（与 mydb 返回的错误类型一致），
// 需要真实表的用例连本机 MySQL，连不上则跳过。
package app

import (
	"testing"
	"time"

	"aiapigo/internal/config"
	"aiapigo/internal/mydb"
)

// TestUsedNonceKey 主键是 sha256(scope|nonce) 前 16 字节 hex：
// 长度 32、不同 scope/不同 nonce 不冲突、拼接歧义可区分。
func TestUsedNonceKey(t *testing.T) {
	k1 := usedNonceKey("userauth:pre_a", "nonce-12345678")
	k2 := usedNonceKey("userauth:pre_b", "nonce-12345678")
	k3 := usedNonceKey("userauth:pre_a", "nonce-87654321")
	if len(k1) != 32 || len(k2) != 32 || len(k3) != 32 {
		t.Fatalf("主键长度应为 32，got %d/%d/%d", len(k1), len(k2), len(k3))
	}
	if k1 == k2 || k1 == k3 || k2 == k3 {
		t.Fatalf("不同 scope/nonce 主键碰撞：%q %q %q", k1, k2, k3)
	}
	// "a:b"+"c" 与 "a"+"b:c" 在旧式 scope+":"+nonce 拼接下会撞，sha256 不会
	if usedNonceKey("a:b", "c") == usedNonceKey("a", "b:c") {
		t.Fatal("scope 与 nonce 拼接歧义未区分")
	}
}

// TestConsumeNonceRejectsInvalid 无 DB 或格式非法时 fail-closed（返回错误而不是放行）。
func TestConsumeNonceRejectsInvalid(t *testing.T) {
	a := &App{}
	if err := a.ConsumeNonce("userauth:pre_a", "nonce-12345678"); err == nil {
		t.Fatal("DB 不可用时 ConsumeNonce 应返回错误（fail-closed）")
	}
	// 有 DB 也不算成功：非法的 nonce 必须在校验阶段就被挡住
	a.DB = mydb.Open(mydb.Config{Host: "127.0.0.1", Port: 1, Timeout: 20 * time.Millisecond, PoolSize: 1})
	if err := a.ConsumeNonce("userauth:pre_a", "short"); err == nil {
		t.Fatal("非法 nonce 应被 ConsumeNonce 拒绝")
	}
	if err := a.ConsumeNonce("userauth:pre_a", ""); err == nil {
		t.Fatal("空 nonce 应被 ConsumeNonce 拒绝")
	}
}

// TestConsumeNonceDuplicateIsRejected 真实 MySQL 下：
// 第一次占用成功、第二次同 scope+nonce 冲突被拒、不同 scope 互不影响。
func TestConsumeNonceDuplicateIsRejected(t *testing.T) {
	pool := openLocalTestDB(t)
	if pool == nil {
		t.Skip("本机 MySQL 不可用，跳过需要真实 used_nonces 表的用例")
	}
	if _, _, err := pool.Exec("CREATE TABLE IF NOT EXISTS used_nonces (" +
		"nonce varchar(64) NOT NULL, expires_at datetime NOT NULL, PRIMARY KEY (nonce), " +
		"KEY idx_expires (expires_at)) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4"); err != nil {
		t.Skipf("建 used_nonces 表失败，跳过：%v", err)
	}
	a := &App{DB: pool, loc: time.UTC}
	nonce := "test-nonce-" + Itoa(int(time.Now().UnixNano()%1e9))
	scope := "userauth:test_" + Itoa(int(time.Now().UnixNano()%1e6))
	t.Cleanup(func() { _, _, _ = pool.Exec("DELETE FROM used_nonces WHERE nonce = ?", usedNonceKey(scope, nonce)) })

	if err := a.ConsumeNonce(scope, nonce); err != nil {
		t.Fatalf("首次占用应成功：%v", err)
	}
	if err := a.ConsumeNonce(scope, nonce); err == nil {
		t.Fatal("重放同 nonce（同 scope）应被拒绝")
	}
	// 不同 scope 的同一 nonce 是另一条主键，不应被误判重放
	otherScope := scope + "_2"
	t.Cleanup(func() {
		_, _, _ = pool.Exec("DELETE FROM used_nonces WHERE nonce = ?", usedNonceKey(otherScope, nonce))
	})
	if err := a.ConsumeNonce(otherScope, nonce); err != nil {
		t.Fatalf("不同 scope 同 nonce 不应冲突：%v", err)
	}
}

// TestSignatureWindowConst 时间窗常量固定 300 秒（协议不可悄悄放宽）。
func TestSignatureWindowConst(t *testing.T) {
	if SignatureWindowSeconds != 300 {
		t.Fatalf("SignatureWindowSeconds 应为 300，got %d", SignatureWindowSeconds)
	}
}

// openLocalTestDB 连本机 MySQL（真实 used_nonces 用例）；连不上返回 nil 由调用方 Skip。
// 连接信息来自项目 common/config.json，与 adminperm_test.go 同口径。
func openLocalTestDB(t *testing.T) *mydb.Pool {
	t.Helper()
	cfg, err := config.Load("../..")
	if err != nil {
		return nil
	}
	pool := mydb.Open(mydb.Config{
		Host: cfg.DB.Host, Port: cfg.DB.Port,
		User: cfg.DB.User, Pass: cfg.DB.Pass, DBName: cfg.DB.Name,
		Timeout: 3 * time.Second, PoolSize: 2,
	})
	if _, err := pool.Query("SELECT 1"); err != nil {
		return nil
	}
	return pool
}
