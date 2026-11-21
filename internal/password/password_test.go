package password

import (
	"fmt"
	"os"
	"os/exec"
	"strings"
	"testing"
)

// phpVerify 调用 PHP 的 password_verify 作为 oracle
func phpVerify(t *testing.T, hash, plain string) bool {
	t.Helper()
	// 用单引号包裹字面量：PHP 双引号会插值 $argon2id 这类变量，hash 串必然含 $
	script := fmt.Sprintf(`echo password_verify('%s', '%s') ? "1" : "0";`,
		strings.ReplaceAll(plain, "'", `\'`), strings.ReplaceAll(hash, "'", `\'`))
	out, err := exec.Command("php", "-r", script).Output()
	if err != nil {
		t.Fatalf("php exec failed: %v", err)
	}
	return strings.TrimSpace(string(out)) == "1"
}

// phpHash 生成 PHP 侧的 argon2id hash（标准参照）
func phpHash(t *testing.T, plain string) string {
	t.Helper()
	out, err := exec.Command("php", "-r",
		fmt.Sprintf(`echo password_hash('%s', PASSWORD_ARGON2ID);`, strings.ReplaceAll(plain, "'", `\'`))).Output()
	if err != nil {
		t.Fatalf("php exec failed: %v", err)
	}
	return strings.TrimSpace(string(out))
}

// TestArgon2VerifyPHPHash 关键测试：Go 必须能验证 PHP 生成的 argon2id
// 这直接决定存量管理员/用户密码能否登录
func TestArgon2VerifyPHPHash(t *testing.T) {
	cases := []string{"admin123", "Passw0rd!", "中文密码测试", "a", strings.Repeat("x", 100)}
	for _, plain := range cases {
		h := phpHash(t, plain)
		ok, err := VerifyArgon2id(plain, h)
		if err != nil {
			t.Fatalf("verify(%q) error: %v (hash=%s)", plain, err, h)
		}
		if !ok {
			t.Fatalf("verify(%q) FAILED against PHP hash %s", plain, h)
		}
		// 错误密码必须拒绝
		bad, err := VerifyArgon2id(plain+"x", h)
		if err != nil {
			t.Fatalf("verify wrong pwd error: %v", err)
		}
		if bad {
			t.Fatalf("wrong password accepted for hash %s", h)
		}
		t.Logf("OK plain=%q hash=%s", plain, h)
	}
}

// TestArgon2PHPMustAcceptOurHash 反向：PHP 必须能验证 Go 生成的 hash
// 这决定「登录成功时懒迁移 bcrypt→argon2id」写回的新 hash 是否可用
func TestArgon2PHPMustAcceptOurHash(t *testing.T) {
	cases := []string{"newpass123", "中文新密码"}
	for _, plain := range cases {
		h, err := HashArgon2id(plain)
		if err != nil {
			t.Fatalf("hash error: %v", err)
		}
		if !phpVerify(t, h, plain) {
			t.Fatalf("PHP rejected our hash %s for plain %q", h, plain)
		}
		if phpVerify(t, h, plain+"x") {
			t.Fatalf("PHP accepted wrong password for %s", h)
		}
		t.Logf("OK our hash accepted by PHP: %s", h)
	}
}

// TestArgon2RoundTrip 自身往返
func TestArgon2RoundTrip(t *testing.T) {
	h, err := HashArgon2id("roundtrip")
	if err != nil {
		t.Fatal(err)
	}
	ok, err := VerifyArgon2id("roundtrip", h)
	if err != nil || !ok {
		t.Fatalf("roundtrip failed: ok=%v err=%v", ok, err)
	}
	if !strings.HasPrefix(h, "$argon2id$v=19$m=65536,t=4,p=1$") {
		t.Fatalf("unexpected hash format (must match PHP defaults): %s", h)
	}
}

func TestMain(m *testing.M) {
	if _, err := exec.LookPath("php"); err != nil {
		fmt.Println("SKIP: php not found, oracle tests unavailable")
		os.Exit(1)
	}
	os.Exit(m.Run())
}
