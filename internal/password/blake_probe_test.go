package password

import (
	"encoding/hex"
	"fmt"
	"testing"
)

func TestBlake2bProbe(t *testing.T) {
	tests := [][]byte{
		{},
		[]byte("abc"),
		[]byte("中文测试"),
		make([]byte, 128),
		make([]byte, 129),
		make([]byte, 300),
	}
	for _, tt := range tests {
		h := blake2bHash(tt, 64)
		fmt.Printf("IN=%s OUT=%s\n", hex.EncodeToString(tt), hex.EncodeToString(h))
	}
}
