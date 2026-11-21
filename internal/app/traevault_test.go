package app

import (
	"fmt"
	"os/exec"
	"strings"
	"testing"
)

const phpVaultBoot = `require '/www/wwwroot/aiapi.yiqit.top/common/bootstrap.php'; require_once '/www/wwwroot/aiapi.yiqit.top/common/trae-vault.php'; `

// TestTraeKDFMatchesPHP KDF 派生必须与 PHP 逐字节一致
func TestTraeKDFMatchesPHP(t *testing.T) {
	cases := []string{
		"0000000000000000000000000000000000000000000000000000000000000000",
		"abcdef0123456789abcdef0123456789abcdef0123456789abcdef0123456789",
		"ffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffff",
	}
	for _, hexKey := range cases {
		code := phpVaultBoot + fmt.Sprintf(`$k = hex2bin('%s'); [$a,$i] = trae_kdf($k);
echo bin2hex($a) . ':' . bin2hex($i);`, hexKey)
		out, err := exec.Command("php", "-r", code).CombinedOutput()
		if err != nil {
			t.Fatalf("php: %v (%s)", err, out)
		}
		lines := strings.Split(strings.TrimSpace(string(out)), "\n")
		phpRes := lines[len(lines)-1]
		parts := strings.SplitN(phpRes, ":", 2)

		key, _ := hexDecode(hexKey)
		goKey, goIV := traeKDF(key)
		goRes := fmt.Sprintf("%x:%x", goKey, goIV)
		if goRes != phpRes {
			t.Errorf("KDF 不一致:\n go =%s\n php=%s", goRes, phpRes)
		}
		_ = parts
	}
	t.Logf("✓ 3 组 KDF 派生与 PHP 逐字节一致")
}

// TestTraeJWTExpMatchesPHP JWT exp 解析与 PHP 一致
func TestTraeJWTExpMatchesPHP(t *testing.T) {
	// 构造一个带 exp 的假 JWT
	tokens := []string{
		"header.eyJleHAiOjE3OTQ3OTY5OTZ9.sig",
		"header.eyJleHAiOjB9.sig",
		"invalid.token",
		"noparts",
	}
	for _, tok := range tokens {
		code := phpVaultBoot + fmt.Sprintf(`echo trae_jwt_exp('%s');`, tok)
		out, _ := exec.Command("php", "-r", code).CombinedOutput()
		lines := strings.Split(strings.TrimSpace(string(out)), "\n")
		var phpExp int64
		fmt.Sscanf(lines[len(lines)-1], "%d", &phpExp)
		goExp := TraeJWTExp(tok)
		if goExp != phpExp {
			t.Errorf("%q: go=%d php=%d", tok, goExp, phpExp)
		}
	}
	t.Logf("✓ %d 个 JWT 的 exp 解析与 PHP 一致", len(tokens))
}

func hexDecode(s string) ([]byte, error) {
	out := make([]byte, len(s)/2)
	for i := 0; i < len(out); i++ {
		var b byte
		fmt.Sscanf(s[i*2:i*2+2], "%02x", &b)
		out[i] = b
	}
	return out, nil
}
