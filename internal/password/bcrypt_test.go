package password

import (
	"fmt"
	"os/exec"
	"strings"
	"testing"
)

func phpBcryptHash(t *testing.T, plain string) string {
	t.Helper()
	out, err := exec.Command("php", "-r",
		fmt.Sprintf(`echo password_hash('%s', PASSWORD_BCRYPT, ['cost'=>10]);`,
			strings.ReplaceAll(plain, "'", `\'`))).Output()
	if err != nil {
		t.Fatalf("php: %v", err)
	}
	return strings.TrimSpace(string(out))
}

// TestBcryptVerifyPHPHash 存量 $2y$ 账号必须能登录
func TestBcryptVerifyPHPHash(t *testing.T) {
	for _, plain := range []string{"admin123", "Passw0rd!", "中文密码", "aa"} {
		h := phpBcryptHash(t, plain)
		if !strings.HasPrefix(h, "$2y$") {
			t.Fatalf("unexpected php hash prefix: %s", h)
		}
		ok, err := VerifyBcrypt(plain, h)
		if err != nil {
			t.Fatalf("verify(%q): %v", plain, err)
		}
		if !ok {
			t.Fatalf("FAILED verify %q against PHP bcrypt %s", plain, h)
		}
		if bad, _ := VerifyBcrypt(plain+"x", h); bad {
			t.Fatalf("wrong password accepted: %s", h)
		}
		t.Logf("OK plain=%q hash=%s", plain, h)
	}
}

// TestBcryptPHPAcceptsOurs 反向：PHP 认可我们生成的 hash
func TestBcryptPHPAcceptsOurs(t *testing.T) {
	h, err := HashBcrypt("ourpass123", 10)
	if err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command("php", "-r",
		fmt.Sprintf(`echo password_verify('ourpass123', '%s') ? "1" : "0";`, h)).Output()
	if err != nil {
		t.Fatalf("php: %v", err)
	}
	if strings.TrimSpace(string(out)) != "1" {
		t.Fatalf("PHP rejected our bcrypt hash: %s", h)
	}
	t.Logf("PHP accepted our bcrypt: %s", h)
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
