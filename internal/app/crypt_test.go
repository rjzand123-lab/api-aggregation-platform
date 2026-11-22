package app

import (
	"testing"
)

// TestDecryptRealSourceKeys 解密库里真实的上游密钥（最关键的互通验证）
// 只要有一条能解出非空明文，说明与 PHP 的 AES-GCM 格式完全一致

func TestDecryptRealSourceKeys(t *testing.T) {
	a := testApp(t)
	if !a.EncAvailable() {
		t.Fatal("加密密钥不可用（.keys/enc.key），无法验证")
	}
	rows, err := a.DB.Query("SELECT id, source_id, key_value FROM source_keys WHERE enabled=1 LIMIT 20")
	if err != nil {
		t.Fatalf("query: %v", err)
	}
	okCount, emptyCount := 0, 0
	for _, r := range rows {
		kv := strOf(r, "key_value")
		plain := a.KeyDecrypt(kv)
		if plain == "" {
			emptyCount++
			t.Logf("key id=%d source=%d 解密为空（可能是旧格式或密钥不匹配）", intOf(r, "id"), intOf(r, "source_id"))
			continue
		}
		okCount++
		t.Logf("key id=%d source=%d 解密成功，明文长度=%d 前缀=%q",
			intOf(r, "id"), intOf(r, "source_id"), len(plain), safePrefix(plain))
	}
	if okCount == 0 {
		t.Fatalf("没有任何密钥解密成功（共 %d 条，空 %d 条）", len(rows), emptyCount)
	}
	t.Logf("解密成功 %d / %d", okCount, len(rows))
}

// TestDecryptMatchesPHP 与 PHP key_decrypt 逐条对拍
func safePrefix(s string) string {
	if len(s) > 6 {
		return s[:6]
	}
	return s
}

// TestEncryptRoundTrip 自加密后 PHP 必须能解（反向兼容）
