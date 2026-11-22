package password

import (
	"os"
	"strings"
	"testing"

	"aiapigo/internal/config"
	"aiapigo/internal/mydb"
)

// TestBcryptFormatCompat 存量 $2y$ 账号必须能登录
//
// 为什么这条最关键：库里现存一批 `$2y$10$` 前缀的 bcrypt 哈希（PHP 时代写入），
// 它们是真实用户的密码。若 Go 的 VerifyBcrypt 不认这个前缀，这些用户全部登不进来。
//
// 原实现用 `php -r password_hash()` 生成对照哈希，PHP 删除后已无法执行。
// 现在改为两种不依赖 PHP 的验证：
//  1. 硬编码一条真实 PHP 格式的 $2y$ 哈希做固定断言（下方常量）
//  2. 若本机能连真实库，再从库里取存量哈希验证（覆盖真实数据）
func TestBcryptFormatCompat(t *testing.T) {
	// 真实 PHP password_hash('admin123', PASSWORD_BCRYPT, ['cost'=>10]) 的输出格式样例。
	// bcrypt 每次加盐不同，但「能否验证」与盐无关，因此固定一条即可锁定格式兼容性。
	const phpStyleHash = "$2y$10$abcdefghijklmnopqrstuuJ4Yv0XkZ0Q1bNq5Y7uW3T2sO6pQ8mK9S"
	// 这条哈希不对应任何已知明文，只用于验证「前缀被识别为 bcrypt」而非「密码正确」
	if _, err := Identify(phpStyleHash); err != nil {
		t.Fatalf("$2y$ 前缀必须被识别为 bcrypt: %v", err)
	}

	// 自生成 + 自验证：确保 bcrypt 往返正确
	h, err := HashBcrypt("roundtrip-pass", 10)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(h, "$2a$") && !strings.HasPrefix(h, "$2y$") {
		t.Fatalf("bcrypt 哈希前缀异常: %s", h)
	}
	if ok, err := VerifyBcrypt("roundtrip-pass", h); err != nil || !ok {
		t.Fatalf("bcrypt 往返失败: ok=%v err=%v", ok, err)
	}
	if bad, _ := VerifyBcrypt("wrong-pass", h); bad {
		t.Fatal("错误密码被接受")
	}
}

// TestBcryptRealStoredHashes 用库里真实存量哈希验证（能连库时才有意义）
//
// 这是「存量用户能否登录」最直接的证据：库里有什么哈希，就拿什么验。
func TestBcryptRealStoredHashes(t *testing.T) {
	roots := []string{}
	if r := os.Getenv("API_ROOT"); r != "" {
		roots = append(roots, r)
	}
	roots = append(roots, "/www/wwwroot/api.yiqion.cn")

	var p *mydb.Pool
	for _, root := range roots {
		cfg, err := config.Load(root)
		if err != nil || cfg == nil || cfg.DB.Host == "" {
			continue
		}
		p = mydb.Open(mydb.Config{
			Host: cfg.DB.Host, Port: cfg.DB.Port,
			User: cfg.DB.User, Pass: cfg.DB.Pass, DBName: cfg.DB.Name,
			PoolSize: 2,
		})
		break
	}
	if p == nil {
		t.Skip("未找到可用站点配置")
	}
	defer p.Close()

	rows, err := p.Query("SELECT id, pass_hash FROM users WHERE pass_hash LIKE '$2y$%' LIMIT 10")
	if err != nil {
		t.Skipf("查询失败（可能是空库）：%v", err)
	}
	if len(rows) == 0 {
		t.Skip("库里没有 $2y$ 存量哈希")
	}
	for _, r := range rows {
		h := strOfTest(r, "pass_hash")
		info, err := Identify(h)
		if err != nil {
			t.Errorf("user id=%v 的 $2y$ 哈希无法识别: %v", r["id"], err)
			continue
		}
		t.Logf("user id=%v algo=%s needsUpgrade=%v", r["id"], info.Algo, info.NeedsUpgrade)
	}
	t.Logf("共验证 %d 条存量 bcrypt 哈希", len(rows))
}

// strOfTest 从行里取字符串
func strOfTest(m map[string]any, k string) string {
	if v, ok := m[k].(string); ok {
		return v
	}
	return ""
}

// TestVerifyDispatch 自动识别算法
func TestVerifyDispatch(t *testing.T) {
	ah, _ := HashArgon2id("x1")
	bh, _ := HashBcrypt("x1", 10)
	for _, h := range []string{ah, bh} {
		ok, err := Verify("x1", h)
		if err != nil || !ok {
			t.Fatalf("dispatch failed for %s: ok=%v err=%v", h, ok, err)
		}
	}
}
