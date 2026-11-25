// 本文件由 sqlite.go 按职责拆分而来（原文件超 200 行硬上限）。
package app

import (
	"encoding/binary"
	"math"
)

// decodeValue 按 serial type 解出值
func decodeValue(st uint64, b []byte) sqliteValue {
	switch st {
	case 0:
		return sqliteValue{Kind: "null"}
	case 8:
		return sqliteValue{Kind: "int", Int: 0}
	case 9:
		return sqliteValue{Kind: "int", Int: 1}
	case 7:
		if len(b) < 8 {
			return sqliteValue{Kind: "null"}
		}
		bits := binary.BigEndian.Uint64(b[:8])
		return sqliteValue{Kind: "float", F: math.Float64frombits(bits)}
	}
	n, kind := serialSize(st)
	if n > len(b) {
		n = len(b)
	}
	switch kind {
	case "int":
		var v int64
		// 大端有符号扩展
		for i := 0; i < n; i++ {
			v = (v << 8) | int64(b[i])
		}
		// 符号位扩展
		if n > 0 && n < 8 {
			shift := uint(64 - 8*n)
			v = (v << shift) >> shift
		}
		return sqliteValue{Kind: "int", Int: v}
	case "text":
		return sqliteValue{Kind: "text", Text: string(b[:n])}
	case "blob":
		cp := make([]byte, n)
		copy(cp, b[:n])
		return sqliteValue{Kind: "blob", Blob: cp}
	}
	return sqliteValue{Kind: "null"}
}

// row 一行（列值切片）
type sqliteRow []sqliteValue

// readPayload 读取 payload（处理溢出页链）
func (db *sqliteDB) readPayload(payload []byte, overflowPage int, total int) []byte {
	out := make([]byte, 0, total)
	out = append(out, payload...)
	cur := overflowPage
	for cur > 0 && len(out) < total {
		pg, err := db.page(cur)
		if err != nil {
			break
		}
		if db.visited[cur] {
			break // 环，防死循环
		}
		db.visited[cur] = true
		// 溢出页：前 4 字节是下一页号，其余是数据
		next := int(binary.BigEndian.Uint32(pg[0:4]))
		out = append(out, pg[4:db.usable]...)
		cur = next
	}
	if len(out) > total {
		out = out[:total]
	}
	return out
}
