package password

import (
	"encoding/hex"
	"testing"
)

// TestArgonKnownVector 使用 PHP + x/crypto 双确认的标准向量
func TestArgonKnownVector(t *testing.T) {
	salt, _ := hex.DecodeString("4a5c8ae92bc3abc0f2551648d338e01e")
	got := argon2ID([]byte("admin123"), salt, Argon2Params{
		Memory: 65536, Iterations: 4, Parallelism: 1, SaltLen: 16, KeyLen: 32,
	})
	want := "21976f5e88c66e2da0688ee3c3797a445da897efa213c9ffa86910e560e6ae0d"
	if gotHex := hex.EncodeToString(got); gotHex != want {
		t.Fatalf("argon2id mismatch:\n got %s\nwant %s", gotHex, want)
	}
}
