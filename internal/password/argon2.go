// Argon2id 核心实现（RFC 9106）。
//
// 逐段对照 golang.org/x/crypto/argon2 的算法语义重写（该库采用 BSD 许可，
// 本项目按其公开算法规范实现，不引入该依赖）。正确性曾以与 PHP password_verify
// 的交叉验证保证，该验证脚本按项目约定不留在代码库中。
package password

import (
	"encoding/binary"
)

const (
	argonVersion = 0x13 // 19
	argonTypeID  = 2    // Argon2id（argon2d=0, argon2i=1, argon2id=2）
	syncPoints   = 4
	blockLength  = 128 // 每个 block 的 uint64 数量
)

type block [blockLength]uint64

// argon2ID 计算 Argon2id tag
func argon2ID(password, salt []byte, p Argon2Params) []byte {
	threads := p.Parallelism
	if threads < 1 {
		threads = 1
	}
	time := p.Iterations

	h0 := initHash(password, salt, nil, nil, time, p.Memory, uint32(threads), p.KeyLen)

	memory := p.Memory / (syncPoints * uint32(threads)) * (syncPoints * uint32(threads))
	if memory < 2*syncPoints*uint32(threads) {
		memory = 2 * syncPoints * uint32(threads)
	}

	B := initBlocks(&h0, memory, uint32(threads))
	processBlocks(B, time, memory, uint32(threads))
	return extractKey(B, memory, uint32(threads), p.KeyLen)
}

// initHash 计算 H0；返回 64 字节 H0 + 8 字节（block 序号 / lane 序号）工作区
func initHash(password, salt, key, data []byte, time, memory, threads, keyLen uint32) [72]byte {
	var h0 [72]byte
	var params [24]byte
	var tmp [4]byte

	h := blake2b512New()
	binary.LittleEndian.PutUint32(params[0:4], threads)
	binary.LittleEndian.PutUint32(params[4:8], keyLen)
	binary.LittleEndian.PutUint32(params[8:12], memory)
	binary.LittleEndian.PutUint32(params[12:16], time)
	binary.LittleEndian.PutUint32(params[16:20], argonVersion)
	binary.LittleEndian.PutUint32(params[20:24], argonTypeID)
	h.Write(params[:])

	binary.LittleEndian.PutUint32(tmp[:], uint32(len(password)))
	h.Write(tmp[:])
	h.Write(password)
	binary.LittleEndian.PutUint32(tmp[:], uint32(len(salt)))
	h.Write(tmp[:])
	h.Write(salt)
	binary.LittleEndian.PutUint32(tmp[:], uint32(len(key)))
	h.Write(tmp[:])
	h.Write(key)
	binary.LittleEndian.PutUint32(tmp[:], uint32(len(data)))
	h.Write(tmp[:])
	h.Write(data)

	sum := h.Sum(nil)
	copy(h0[:64], sum)
	return h0
}

// initBlocks 用 H0 初始化每个 lane 的前两块
func initBlocks(h0 *[72]byte, memory, threads uint32) []block {
	var block0 [1024]byte
	B := make([]block, memory)
	for lane := uint32(0); lane < threads; lane++ {
		j := lane * (memory / threads)
		// 高 4 字节写 lane 号
		binary.LittleEndian.PutUint32(h0[68:], lane)

		// 第 0 块
		binary.LittleEndian.PutUint32(h0[64:], 0)
		blake2bLong(block0[:], h0[:])
		loadBlock(&B[j+0], block0[:])

		// 第 1 块
		binary.LittleEndian.PutUint32(h0[64:], 1)
		blake2bLong(block0[:], h0[:])
		loadBlock(&B[j+1], block0[:])
	}
	return B
}

// processBlocks 按 pass → slice → lane 顺序填充内存
func processBlocks(B []block, time, memory, threads uint32) {
	lanes := memory / threads
	segments := lanes / syncPoints

	for n := uint32(0); n < time; n++ {
		for slice := uint32(0); slice < syncPoints; slice++ {
			for lane := uint32(0); lane < threads; lane++ {
				processSegment(B, n, slice, lane, memory, lanes, segments, threads, time)
			}
		}
	}
}

// processSegment 填充一个 segment
func processSegment(B []block, n, slice, lane, memory, lanes, segments, threads, time uint32) {
	var addresses, in, zero block
	dataIndependent := n == 0 && slice < syncPoints/2
	if dataIndependent {
		in[0] = uint64(n)
		in[1] = uint64(lane)
		in[2] = uint64(slice)
		in[3] = uint64(memory)
		in[4] = uint64(time)
		in[5] = uint64(argonTypeID)
	}

	index := uint32(0)
	if n == 0 && slice == 0 {
		index = 2 // 前两块已由 H0 生成
		if dataIndependent {
			in[6]++
			fillBlock(&addresses, &in, &zero, false)
			fillBlock(&addresses, &addresses, &zero, false)
		}
	}

	offset := lane*lanes + slice*segments + index
	var random uint64
	for index < segments {
		prev := offset - 1
		if index == 0 && slice == 0 {
			prev += lanes // 环绕到该 lane 的最后一块
		}
		if dataIndependent {
			if index%blockLength == 0 {
				in[6]++
				fillBlock(&addresses, &in, &zero, false)
				fillBlock(&addresses, &addresses, &zero, false)
			}
			random = addresses[index%blockLength]
		} else {
			random = B[prev][0]
		}
		newOffset := indexAlpha(random, lanes, segments, threads, n, slice, lane, index)
		fillBlock(&B[offset], &B[prev], &B[newOffset], true)
		index++
		offset++
	}
}

// ---- 合并自 argon2_part2.go ----

// 本文件由 argon2.go 按职责拆分而来（原文件超 200 行硬上限）。

// indexAlpha 计算参考 block 索引
func indexAlpha(rand uint64, lanes, segments, threads, n, slice, lane, index uint32) uint32 {
	refLane := uint32(rand>>32) % threads
	if n == 0 && slice == 0 {
		refLane = lane
	}
	m, s := 3*segments, ((slice+1)%syncPoints)*segments
	if lane == refLane {
		m += index
	}
	if n == 0 {
		m, s = slice*segments, 0
		if slice == 0 || lane == refLane {
			m += index
		}
	}
	if index == 0 || lane == refLane {
		m--
	}
	return phi(rand, uint64(m), uint64(s), refLane, lanes)
}

func phi(rand, m, s uint64, lane, lanes uint32) uint32 {
	p := rand & 0xFFFFFFFF
	p = (p * p) >> 32
	p = (p * m) >> 32
	return lane*lanes + uint32((s+m-(p+1))%uint64(lanes))
}

// fillBlock 计算 out；xor=false 对应参考的 processBlock（out = in1^in2^t），
// xor=true 对应 processBlockXOR（out ^= in1^in2^t）
func fillBlock(out, in1, in2 *block, xor bool) {
	var t block
	for i := range t {
		t[i] = in1[i] ^ in2[i]
	}
	for i := 0; i < blockLength; i += 16 {
		blamkaGeneric(
			&t[i+0], &t[i+1], &t[i+2], &t[i+3],
			&t[i+4], &t[i+5], &t[i+6], &t[i+7],
			&t[i+8], &t[i+9], &t[i+10], &t[i+11],
			&t[i+12], &t[i+13], &t[i+14], &t[i+15],
		)
	}
	for i := 0; i < blockLength/8; i += 2 {
		blamkaGeneric(
			&t[i], &t[i+1], &t[16+i], &t[16+i+1],
			&t[32+i], &t[32+i+1], &t[48+i], &t[48+i+1],
			&t[64+i], &t[64+i+1], &t[80+i], &t[80+i+1],
			&t[96+i], &t[96+i+1], &t[112+i], &t[112+i+1],
		)
	}
	if xor {
		for i := range out {
			out[i] ^= t[i] ^ in1[i] ^ in2[i]
		}
	} else {
		for i := range out {
			out[i] = t[i] ^ in1[i] ^ in2[i]
		}
	}
}

// ---- 合并自 argon2_part3.go ----

// 本文件由 argon2.go 按职责拆分而来（原文件超 200 行硬上限）。

// blamkaGeneric 一次完整 blamka 变换（8 个 G，作用于 16 个元素）。
// 必须整体读取 16 个值到局部变量、整体写回：后 4 个 G 依赖前 4 个 G 更新过的值，
// 若每个 G 独立读写会读到陈旧值（这是最容易写错的地方）。
func blamkaGeneric(t00, t01, t02, t03, t04, t05, t06, t07, t08, t09, t10, t11, t12, t13, t14, t15 *uint64) {
	v00, v01, v02, v03 := *t00, *t01, *t02, *t03
	v04, v05, v06, v07 := *t04, *t05, *t06, *t07
	v08, v09, v10, v11 := *t08, *t09, *t10, *t11
	v12, v13, v14, v15 := *t12, *t13, *t14, *t15

	// ---- 第 1 组 G(a,b,c,d) = (0,4,8,12) ----
	v00 += v04 + 2*uint64(uint32(v00))*uint64(uint32(v04))
	v12 ^= v00
	v12 = v12>>32 | v12<<32
	v08 += v12 + 2*uint64(uint32(v08))*uint64(uint32(v12))
	v04 ^= v08
	v04 = v04>>24 | v04<<40
	v00 += v04 + 2*uint64(uint32(v00))*uint64(uint32(v04))
	v12 ^= v00
	v12 = v12>>16 | v12<<48
	v08 += v12 + 2*uint64(uint32(v08))*uint64(uint32(v12))
	v04 ^= v08
	v04 = v04>>63 | v04<<1

	// ---- 第 2 组 (1,5,9,13) ----
	v01 += v05 + 2*uint64(uint32(v01))*uint64(uint32(v05))
	v13 ^= v01
	v13 = v13>>32 | v13<<32
	v09 += v13 + 2*uint64(uint32(v09))*uint64(uint32(v13))
	v05 ^= v09
	v05 = v05>>24 | v05<<40
	v01 += v05 + 2*uint64(uint32(v01))*uint64(uint32(v05))
	v13 ^= v01
	v13 = v13>>16 | v13<<48
	v09 += v13 + 2*uint64(uint32(v09))*uint64(uint32(v13))
	v05 ^= v09
	v05 = v05>>63 | v05<<1

	// ---- 第 3 组 (2,6,10,14) ----
	v02 += v06 + 2*uint64(uint32(v02))*uint64(uint32(v06))
	v14 ^= v02
	v14 = v14>>32 | v14<<32
	v10 += v14 + 2*uint64(uint32(v10))*uint64(uint32(v14))
	v06 ^= v10
	v06 = v06>>24 | v06<<40
	v02 += v06 + 2*uint64(uint32(v02))*uint64(uint32(v06))
	v14 ^= v02
	v14 = v14>>16 | v14<<48
	v10 += v14 + 2*uint64(uint32(v10))*uint64(uint32(v14))
	v06 ^= v10
	v06 = v06>>63 | v06<<1

	// ---- 第 4 组 (3,7,11,15) ----
	v03 += v07 + 2*uint64(uint32(v03))*uint64(uint32(v07))
	v15 ^= v03
	v15 = v15>>32 | v15<<32
	v11 += v15 + 2*uint64(uint32(v11))*uint64(uint32(v15))
	v07 ^= v11
	v07 = v07>>24 | v07<<40
	v03 += v07 + 2*uint64(uint32(v03))*uint64(uint32(v07))
	v15 ^= v03
	v15 = v15>>16 | v15<<48
	v11 += v15 + 2*uint64(uint32(v11))*uint64(uint32(v15))
	v07 ^= v11
	v07 = v07>>63 | v07<<1

	// ---- 第 5 组 (0,5,10,15) ----
	v00 += v05 + 2*uint64(uint32(v00))*uint64(uint32(v05))
	v15 ^= v00
	v15 = v15>>32 | v15<<32
	v10 += v15 + 2*uint64(uint32(v10))*uint64(uint32(v15))
	v05 ^= v10
	v05 = v05>>24 | v05<<40
	v00 += v05 + 2*uint64(uint32(v00))*uint64(uint32(v05))
	v15 ^= v00
	v15 = v15>>16 | v15<<48
	v10 += v15 + 2*uint64(uint32(v10))*uint64(uint32(v15))
	v05 ^= v10
	v05 = v05>>63 | v05<<1

	// ---- 第 6 组 (1,6,11,12) ----
	v01 += v06 + 2*uint64(uint32(v01))*uint64(uint32(v06))
	v12 ^= v01
	v12 = v12>>32 | v12<<32
	v11 += v12 + 2*uint64(uint32(v11))*uint64(uint32(v12))
	v06 ^= v11
	v06 = v06>>24 | v06<<40
	v01 += v06 + 2*uint64(uint32(v01))*uint64(uint32(v06))
	v12 ^= v01
	v12 = v12>>16 | v12<<48
	v11 += v12 + 2*uint64(uint32(v11))*uint64(uint32(v12))
	v06 ^= v11
	v06 = v06>>63 | v06<<1

	// ---- 第 7 组 (2,7,8,13) ----
	v02 += v07 + 2*uint64(uint32(v02))*uint64(uint32(v07))
	v13 ^= v02
	v13 = v13>>32 | v13<<32
	v08 += v13 + 2*uint64(uint32(v08))*uint64(uint32(v13))
	v07 ^= v08
	v07 = v07>>24 | v07<<40
	v02 += v07 + 2*uint64(uint32(v02))*uint64(uint32(v07))
	v13 ^= v02
	v13 = v13>>16 | v13<<48
	v08 += v13 + 2*uint64(uint32(v08))*uint64(uint32(v13))
	v07 ^= v08
	v07 = v07>>63 | v07<<1

	// ---- 第 8 组 (3,4,9,14) ----
	v03 += v04 + 2*uint64(uint32(v03))*uint64(uint32(v04))
	v14 ^= v03
	v14 = v14>>32 | v14<<32
	v09 += v14 + 2*uint64(uint32(v09))*uint64(uint32(v14))
	v04 ^= v09
	v04 = v04>>24 | v04<<40
	v03 += v04 + 2*uint64(uint32(v03))*uint64(uint32(v04))
	v14 ^= v03
	v14 = v14>>16 | v14<<48
	v09 += v14 + 2*uint64(uint32(v09))*uint64(uint32(v14))
	v04 ^= v09
	v04 = v04>>63 | v04<<1

	*t00, *t01, *t02, *t03 = v00, v01, v02, v03
	*t04, *t05, *t06, *t07 = v04, v05, v06, v07
	*t08, *t09, *t10, *t11 = v08, v09, v10, v11
	*t12, *t13, *t14, *t15 = v12, v13, v14, v15
}

// extractKey 取最后一块并派生 tag
func extractKey(B []block, memory, threads, keyLen uint32) []byte {
	lanes := memory / threads
	for lane := uint32(0); lane < threads-1; lane++ {
		for i, v := range B[(lane*lanes)+lanes-1] {
			B[memory-1][i] ^= v
		}
	}
	var blk [1024]byte
	for i, v := range B[memory-1] {
		binary.LittleEndian.PutUint64(blk[i*8:], v)
	}
	key := make([]byte, keyLen)
	blake2bLong(key, blk[:])
	return key
}

func loadBlock(b *block, src []byte) {
	for i := 0; i < blockLength; i++ {
		b[i] = binary.LittleEndian.Uint64(src[i*8:])
	}
}
