package password

import (
	"strings"
	"testing"
)

// TestArgon2RoundTrip 自加密自校验，且格式必须与既有存量哈希兼容
//
// 为什么保留这条：它不依赖任何外部 oracle——哈希格式前缀（$argon2id$v=19$m=65536,t=4,p=1$）
// 是硬契约，存量管理员/用户密码能否登录全看它。原「用 PHP 生成 hash 再验证」的
// 对拍测试已随 PHP 删除而失效并移除。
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
	// 错误密码必须拒绝
	if bad, err := VerifyArgon2id("roundtrip-x", h); err != nil || bad {
		t.Fatalf("错误密码应被拒绝: ok=%v err=%v", bad, err)
	}
}
