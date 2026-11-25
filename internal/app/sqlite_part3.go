// 本文件由 sqlite.go 按职责拆分而来（原文件超 200 行硬上限）。
package app

import (
	"encoding/binary"
)

// walkTable 遍历 B-tree 表页，对每行回调
//
// 返回 false 表示中止遍历。
func (db *sqliteDB) walkTable(rootPage int, leafBytes int, onRow func(row sqliteRow) bool) error {
	visitedPages := make(map[int]bool)
	var walk func(pgno int, depth int) (bool, error)
	walk = func(pgno int, depth int) (bool, error) {
		if depth > 32 || visitedPages[pgno] {
			return false, nil
		}
		visitedPages[pgno] = true
		pg, err := db.page(pgno)
		if err != nil {
			return false, err
		}
		hdrOff := 0
		if pgno == 1 {
			hdrOff = 100 // 第 1 页有 100 字节文件头
		}
		if hdrOff+8 > len(pg) {
			return false, errSQLite
		}
		pageType := pg[hdrOff]
		nCells := int(binary.BigEndian.Uint16(pg[hdrOff+3 : hdrOff+5]))
		// cell pointer 数组起点
		ptrBase := hdrOff + 8
		if pageType == 0x0d { // 叶表页
			ptrBase = hdrOff + 8
		} else if pageType == 0x05 { // 内部表页
			ptrBase = hdrOff + 12
		} else {
			return false, nil // 非表页（索引页等）
		}
		for i := 0; i < nCells; i++ {
			p := ptrBase + i*2
			if p+2 > len(pg) {
				break
			}
			cellOff := int(binary.BigEndian.Uint16(pg[p : p+2]))
			if cellOff <= 0 || cellOff >= len(pg) {
				continue
			}
			if pageType == 0x05 {
				// 内部页：4 字节左子页号 + varint key
				if cellOff+4 > len(pg) {
					continue
				}
				child := int(binary.BigEndian.Uint32(pg[cellOff : cellOff+4]))
				stop, werr := walk(child, depth+1)
				if werr != nil {
					return false, werr
				}
				if stop {
					return true, nil
				}
				continue
			}
			// 叶页：varint payloadLen + varint rowid + payload(+溢出页)
			off := cellOff
			payloadLen, n1 := readVarint(pg[off:])
			if n1 == 0 {
				continue
			}
			off += n1
			_, n2 := readVarint(pg[off:])
			if n2 == 0 {
				continue
			}
			off += n2
			// 本地 payload 大小：U = usable - 35
			u := db.usable - 35
			var local, overflow int
			plen := int(payloadLen)
			if plen <= u {
				local = plen
				overflow = 0
			} else {
				// M = ((U-12)*32/255)-23
				m := ((u - 12) * 32 / 255) - 23
				k := m + ((plen - m) % (u - 4))
				if k <= u {
					local = k
				} else {
					local = m
				}
				// 本地 payload 后面的 4 字节是溢出页号
				if off+local+4 > len(pg) {
					continue
				}
				overflow = int(binary.BigEndian.Uint32(pg[off+local : off+local+4]))
			}
			if off+local > len(pg) {
				continue
			}
			payload := pg[off : off+local]
			if overflow > 0 {
				payload = db.readPayload(payload, overflow, plen)
			}
			row, rerr := parseRecord(payload, leafBytes)
			if rerr != nil {
				continue
			}
			if !onRow(row) {
				return true, nil
			}
		}
		return false, nil
	}
	_, err := walk(rootPage, 0)
	return err
}

// parseRecord 解析一行记录
func parseRecord(payload []byte, _ int) (sqliteRow, error) {
	if len(payload) == 0 {
		return nil, errSQLite
	}
	// header: varint headerLen, 然后一串 varint serial type
	headerLen, n := readVarint(payload)
	if n == 0 || int(headerLen) > len(payload) {
		return nil, errSQLite
	}
	hdr := payload[n:headerLen]
	body := payload[headerLen:]

	// 先读全部 serial type
	var serials []uint64
	pos := 0
	for pos < len(hdr) {
		st, k := readVarint(hdr[pos:])
		if k == 0 {
			break
		}
		serials = append(serials, st)
		pos += k
	}

	row := make(sqliteRow, 0, len(serials))
	bpos := 0
	for _, st := range serials {
		size, _ := serialSize(st)
		if bpos+size > len(body) {
			row = append(row, sqliteValue{Kind: "null"})
			bpos = len(body)
			continue
		}
		row = append(row, decodeValue(st, body[bpos:bpos+size]))
		bpos += size
	}
	return row, nil
}
