// Blake2b 实现（RFC 7693），供 Argon2 使用。
//
// 只需两种输出：512 位（Argon2 的 H0）与变长（Argon2 的 H'）。
// 用 PHP 的 hash('blake2b', ...) 作为 oracle 交叉验证。
package password

import (
	"encoding/binary"
	"math/bits"
)

// blake2bIV RFC 7693 初始向量
var blake2bIV = [8]uint64{
	0x6a09e667f3bcc908, 0xbb67ae8584caa73b,
	0x3c6ef372fe94f82b, 0xa54ff53a5f1d36f1,
	0x510e527fade682d1, 0x9b05688c2b3e6c1f,
	0x1f83d9abfb41bd6b, 0x5be0cd19137e2179,
}

// blake2bSigma 消息调度表
var blake2bSigma = [12][16]byte{
	{0, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15},
	{14, 10, 4, 8, 9, 15, 13, 6, 1, 12, 0, 2, 11, 7, 5, 3},
	{11, 8, 12, 0, 5, 2, 15, 13, 10, 14, 3, 6, 7, 1, 9, 4},
	{7, 9, 3, 1, 13, 12, 11, 14, 2, 6, 5, 10, 4, 0, 15, 8},
	{9, 0, 5, 7, 2, 4, 10, 15, 14, 1, 11, 12, 6, 8, 3, 13},
	{2, 12, 6, 10, 0, 11, 8, 3, 4, 13, 7, 5, 15, 14, 1, 9},
	{12, 5, 1, 15, 14, 13, 4, 10, 0, 7, 6, 3, 9, 2, 8, 11},
	{13, 11, 7, 14, 12, 1, 3, 9, 5, 0, 15, 4, 8, 6, 2, 10},
	{6, 15, 14, 9, 11, 3, 0, 8, 12, 2, 13, 7, 1, 4, 10, 5},
	{10, 2, 8, 4, 7, 6, 1, 5, 15, 11, 9, 14, 3, 12, 13, 0},
	{0, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15},
	{14, 10, 4, 8, 9, 15, 13, 6, 1, 12, 0, 2, 11, 7, 5, 3},
}

// blake2b 状态
type blake2bState struct {
	h   [8]uint64
	t   [2]uint64
	buf [128]byte
	n   int
	out int
}

// blake2bNew 新建（out 为输出字节数）
func blake2bNew(out int) *blake2bState {
	s := &blake2bState{out: out}
	s.h = blake2bIV
	// 参数块：digest_length, key_length=0, fanout=1, depth=1
	s.h[0] ^= 0x01010000 ^ uint64(out)
	return s
}

func blake2b512New() *blake2bState { return blake2bNew(64) }

func (s *blake2bState) Write(p []byte) {
	for len(p) > 0 {
		// 缓冲区满时先压缩（非最后一次，因此保留 1 字节缓冲语义）
		if s.n == 128 {
			s.t[0] += 128
			if s.t[0] < 128 {
				s.t[1]++
			}
			s.compress(s.buf[:], false)
			s.n = 0
		}
		c := copy(s.buf[s.n:], p)
		s.n += c
		p = p[c:]
	}
}

func (s *blake2bState) Sum(_ []byte) []byte {
	// 复制状态以便可重复调用
	t := *s
	t.t[0] += uint64(t.n)
	if t.t[0] < uint64(t.n) {
		t.t[1]++
	}
	for i := t.n; i < 128; i++ {
		t.buf[i] = 0
	}
	t.compress(t.buf[:], true)
	out := make([]byte, t.out)
	for i := 0; i < t.out; i++ {
		out[i] = byte(t.h[i/8] >> (8 * (i % 8)))
	}
	return out
}

func (s *blake2bState) compress(block []byte, last bool) {
	var m [16]uint64
	for i := 0; i < 16; i++ {
		m[i] = binary.LittleEndian.Uint64(block[i*8:])
	}
	var v [16]uint64
	copy(v[:8], s.h[:])
	copy(v[8:], blake2bIV[:])
	v[12] ^= s.t[0]
	v[13] ^= s.t[1]
	if last {
		v[14] = ^v[14]
	}
	for r := 0; r < 12; r++ {
		sig := blake2bSigma[r]
		blake2bG(&v, 0, 4, 8, 12, m[sig[0]], m[sig[1]])
		blake2bG(&v, 1, 5, 9, 13, m[sig[2]], m[sig[3]])
		blake2bG(&v, 2, 6, 10, 14, m[sig[4]], m[sig[5]])
		blake2bG(&v, 3, 7, 11, 15, m[sig[6]], m[sig[7]])
		blake2bG(&v, 0, 5, 10, 15, m[sig[8]], m[sig[9]])
		blake2bG(&v, 1, 6, 11, 12, m[sig[10]], m[sig[11]])
		blake2bG(&v, 2, 7, 8, 13, m[sig[12]], m[sig[13]])
		blake2bG(&v, 3, 4, 9, 14, m[sig[14]], m[sig[15]])
	}
	for i := 0; i < 8; i++ {
		s.h[i] ^= v[i] ^ v[i+8]
	}
}

func blake2bG(v *[16]uint64, a, b, c, d int, x, y uint64) {
	v[a] = v[a] + v[b] + x
	v[d] = bits.RotateLeft64(v[d]^v[a], -32)
	v[c] = v[c] + v[d]
	v[b] = bits.RotateLeft64(v[b]^v[c], -24)
	v[a] = v[a] + v[b] + y
	v[d] = bits.RotateLeft64(v[d]^v[a], -16)
	v[c] = v[c] + v[d]
	v[b] = bits.RotateLeft64(v[b]^v[c], -63)
}

// blake2bHash 一次性计算
func blake2bHash(data []byte, out int) []byte {
	s := blake2bNew(out)
	s.Write(data)
	return s.Sum(nil)
}

// blake2bLong Argon2 的 H'（变长输出，RFC 9106 §3.3）
//
// 规则：
//   outLen <= 64：H'(X) = Blake2b(outLen, LE32(outLen) || X)
//   outLen >  64：先算 V1 = Blake2b-64(LE32(outLen) || X)，
//                 取前 32 字节；之后反复 V = Blake2b-64(V) 取前 32，
//                 直到剩余 <= 64，最后用 Blake2b(remaining, V) 收尾
func blake2bLong(out []byte, in []byte) {
	outLen := len(out)
	var lenBuf [4]byte
	binary.LittleEndian.PutUint32(lenBuf[:], uint32(outLen))

	if outLen <= 64 {
		s := blake2bNew(outLen)
		s.Write(lenBuf[:])
		s.Write(in)
		copy(out, s.Sum(nil))
		return
	}

	// 第一段
	s := blake2bNew(64)
	s.Write(lenBuf[:])
	s.Write(in)
	v := s.Sum(nil)
	copy(out, v[:32])
	pos := 32
	remaining := outLen - 32

	for remaining > 64 {
		s := blake2bNew(64)
		s.Write(v)
		v = s.Sum(nil)
		copy(out[pos:], v[:32])
		pos += 32
		remaining -= 32
	}
	// 收尾：剩余长度不足 64，用该长度做 Blake2b
	s = blake2bNew(remaining)
	s.Write(v)
	copy(out[pos:], s.Sum(nil))
}

// blake2bLongFull 便捷：out 长度由切片决定
func blake2bLongFull(out []byte, in []byte) {
	blake2bLong(out, in)
}
