package password

import (
	"encoding/hex"
	"testing"
)

func TestSmallVectors(t *testing.T) {
	for _, mem := range []uint32{8, 16} {
		got := argon2ID([]byte("pw"), []byte("saltsaltsaltsalt"), Argon2Params{
			Memory: mem, Iterations: 1, Parallelism: 1, SaltLen: 16, KeyLen: 32,
		})
		t.Logf("MINE m=%d key=%s", mem, hex.EncodeToString(got))
	}
}
