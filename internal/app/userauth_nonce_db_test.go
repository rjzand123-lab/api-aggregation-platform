// 阶段 7 T7.14：VerifyUserAuthSignature 的端到端防重放测试（需要本机 MySQL）。
//
// 场景：注册一条临时 app_api_keys（明文 secret 走 KeyEncrypt / KeyDecrypt 同一路径），
// 1) 正常 GET 带 nonce 的签名 → 通过；
// 2) 同一 nonce 重放同一请求 → 拒绝「Nonce 已使用」；
// 3) 全新 nonce 的新请求 → 通过；
// 4) 过期时间戳 → 拒绝「签名已过期」；
// 5) 缺 nonce（旧 GET 形态）→ 拒绝。
package app

import (
	"crypto/hmac"
	"crypto/sha512"
	"encoding/hex"
	"strconv"
	"testing"
	"time"

	"aiapigo/internal/config"
	"aiapigo/internal/mydb"
)

// openLocalMySQL 连本机 MySQL（config.Load 读项目配置）；连不上返回 nil。
func openLocalMySQL(t *testing.T) *mydb.Pool {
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

// usedNonceReady 确保 used_nonces 表存在（没有则跳过，不替别人建表）。
func usedNonceReady(t *testing.T, pool *mydb.Pool) bool {
	t.Helper()
	rows, err := pool.Query("SHOW TABLES LIKE 'used_nonces'")
	return err == nil && len(rows) > 0
}

func TestVerifyUserAuthSignatureNonceReplay(t *testing.T) {
	pool := openLocalMySQL(t)
	if pool == nil {
		t.Skip("本机 MySQL 不可用，跳过签名的防重放端到端用例")
	}
	if !usedNonceReady(t, pool) {
		t.Skip("used_nonces 表不存在（迁移尚未执行），跳过")
	}
	// 加密密钥来自站点 .keys/enc.key（encKey 用 Cfg.Root 拼路径）；用真实根目录，
	// 这样 KeyEncrypt/KeyDecrypt 走与线上完全相同的路径。
	cfg, _ := config.Load("../..")
	root := ""
	if cfg != nil {
		root = cfg.Root
	}
	a := &App{DB: pool, Cfg: &config.Config{Root: root}}
	// 临时应用 Key：prefix 唯一，secret 走与线上相同的加解密路径
	prefix := "sigtest_" + strconv.FormatInt(time.Now().UnixNano()%1e9, 10)
	secret := "test-secret-" + prefix
	enc, eerr := a.KeyEncrypt(secret)
	if eerr != nil || enc == "" {
		t.Skipf("KeyEncrypt 不可用（未配置主密钥），跳过：%v", eerr)
	}
	_, id, err := pool.Exec(
		"INSERT INTO app_api_keys (prefix, secret, permissions, status) VALUES (?, ?, ?, 1)",
		prefix, enc, `["auth.login"]`)
	if err != nil {
		t.Fatalf("建临时 app_api_key 失败：%v", err)
	}
	t.Cleanup(func() { _, _, _ = pool.Exec("DELETE FROM app_api_keys WHERE id = ?", id) })
	nonce := "nonce-" + strconv.FormatInt(time.Now().UnixNano()%1e9, 10)
	t.Cleanup(func() {
		_, _, _ = pool.Exec("DELETE FROM used_nonces WHERE nonce = ?", usedNonceKey("userauth:"+prefix, nonce))
	})
	body := `{"login":"a@b.com"}`
	now := time.Now().Unix()
	mk := func(ts int64, n string) string {
		h := hmac.New(sha512.New, []byte(secret))
		h.Write([]byte(strconv.FormatInt(ts, 10) + "." + n + "." + body))
		return hex.EncodeToString(h.Sum(nil))
	}
	header := func(ts int64, n string) string {
		return "t=" + strconv.FormatInt(ts, 10) + ",nonce=" + n + ",v1=" + mk(ts, n)
	}

	// 1) 首次带 nonce 的 GET 形态请求：通过
	if ok, msg := a.VerifyUserAuthSignature(prefix, header(now, nonce), body, "auth.login"); !ok {
		t.Fatalf("首次签名应通过，got msg=%q", msg)
	}
	// 2) 原样重放同一 nonce：拒绝
	if ok, msg := a.VerifyUserAuthSignature(prefix, header(now, nonce), body, "auth.login"); ok {
		t.Fatal("同一 nonce 重放应被拒绝")
	} else if msg == "" {
		t.Fatal("重放应带拒绝原因")
	}
	// 3) 全新 nonce：通过（证明上一步拒绝的是「重放」而不是「签错」）
	nonce2 := nonce + "b"
	t.Cleanup(func() {
		_, _, _ = pool.Exec("DELETE FROM used_nonces WHERE nonce = ?", usedNonceKey("userauth:"+prefix, nonce2))
	})
	if ok, msg := a.VerifyUserAuthSignature(prefix, header(now, nonce2), body, "auth.login"); !ok {
		t.Fatalf("新 nonce 应通过，got msg=%q", msg)
	}
	// 4) 过期时间戳（超 300s 窗）：拒绝
	old := now - SignatureWindowSeconds - 100
	if ok, msg := a.VerifyUserAuthSignature(prefix, header(old, nonce+"old"), body, "auth.login"); ok {
		t.Fatal("过期时间戳应被拒绝")
	} else if msg == "" {
		t.Fatal("过期时间戳应带拒绝原因")
	}
	// 5) 缺 nonce（旧 GET 形态 t + v1）：签名串里 nonce 段为空 → 形态校验先拒绝
	legacy := "t=" + strconv.FormatInt(now, 10) + ",v1=" + mk(now, "")
	if ok, _ := a.VerifyUserAuthSignature(prefix, legacy, body, "auth.login"); ok {
		t.Fatal("缺 nonce 的旧 GET 签名应被拒绝（防重放）")
	}
	// 6) 错误签名：拒绝，且不会占用 nonce（不能造成「抢注」）
	badH := "t=" + strconv.FormatInt(now, 10) + ",nonce=" + nonce + "x,v1=" + mk(now, "wrong")
	if ok, _ := a.VerifyUserAuthSignature(prefix, badH, body, "auth.login"); ok {
		t.Fatal("错误签名应被拒绝")
	}
	t.Cleanup(func() {
		_, _, _ = pool.Exec("DELETE FROM used_nonces WHERE nonce = ?", usedNonceKey("userauth:"+prefix, nonce+"x"))
	})
	if ok, msg := a.VerifyUserAuthSignature(prefix, header(now, nonce+"x"), body, "auth.login"); !ok {
		t.Fatalf("错误签名不应占用 nonce，正确重发应通过，got msg=%q", msg)
	}
}
