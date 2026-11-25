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
	argonVersion  = 0x13 // 19
	argonTypeID   = 2    // Argon2id（argon2d=0, argon2i=1, argon2id=2）
	syncPoints    = 4
	blockLength   = 128 // 每个 block 的 uint64 数量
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
