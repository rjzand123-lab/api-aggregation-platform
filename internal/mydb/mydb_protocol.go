// 本文件由 mydb.go 按职责拆分而来（原文件超 200 行硬上限）。
package mydb

import (
	"errors"
	"io"
	"time"
)

// nativePassword 计算 mysql_native_password 应答：
// SHA1(pwd) XOR SHA1(scramble + SHA1(SHA1(pwd)))
func nativePassword(pass string, salt []byte) []byte {
	if pass == "" {
		return nil
	}
	h1 := sha1sum([]byte(pass))
	h2 := sha1sum(h1)
	h3 := sha1sum(append(append([]byte{}, salt...), h2...))
	out := make([]byte, len(h1))
	for i := range h1 {
		out[i] = h1[i] ^ h3[i]
	}
	return out
}

// ---------------------------------------------------------------- 包读写

func (c *Conn) readPacket() ([]byte, error) {
	_ = c.nc.SetReadDeadline(time.Now().Add(c.build.Timeout))
	hdr := make([]byte, 4)
	if _, err := io.ReadFull(c.r, hdr); err != nil {
		return nil, err
	}
	n := int(hdr[0]) | int(hdr[1])<<8 | int(hdr[2])<<16
	c.seq = hdr[3] + 1
	if n == 0 {
		return []byte{}, nil
	}
	buf := make([]byte, n)
	if _, err := io.ReadFull(c.r, buf); err != nil {
		return nil, err
	}
	return buf, nil
}

func (c *Conn) writePacket(payload []byte) error {
	_ = c.nc.SetWriteDeadline(time.Now().Add(c.build.Timeout))
	hdr := []byte{
		byte(len(payload)), byte(len(payload) >> 8), byte(len(payload) >> 16), c.seq,
	}
	if _, err := c.nc.Write(append(hdr, payload...)); err != nil {
		return err
	}
	c.seq++
	return nil
}

// ---------------------------------------------------------------- 查询执行

func (c *Conn) exec(sql string) (int64, int64, error) {
	c.seq = 0 // 每条新命令的序列号必须从 0 开始
	pkt := append([]byte{comQuery}, []byte(sql)...)
	if err := c.writePacket(pkt); err != nil {
		return 0, 0, err
	}
	res, err := c.readResult()
	if err != nil {
		return 0, 0, err
	}
	return res.affected, res.lastID, nil
}

func (c *Conn) query(sql string) ([]map[string]any, error) {
	c.seq = 0 // 每条新命令的序列号必须从 0 开始
	pkt := append([]byte{comQuery}, []byte(sql)...)
	if err := c.writePacket(pkt); err != nil {
		return nil, err
	}
	res, err := c.readResult()
	if err != nil {
		return nil, err
	}
	return res.rows, nil
}

type result struct {
	affected int64
	lastID   int64
	rows     []map[string]any
}

func (c *Conn) readResult() (*result, error) {
	first, err := c.readPacket()
	if err != nil {
		return nil, err
	}
	if len(first) == 0 {
		return nil, errors.New("mydb: empty response")
	}
	switch first[0] {
	case 0x00: // OK
		affected, lastID, _, _, _ := parseOK(first)
		return &result{affected: affected, lastID: lastID}, nil
	case 0xff:
		return nil, parseErr(first)
	case 0xfb: // LOCAL INFILE —— 不使用
		return nil, errors.New("mydb: local infile not supported")
	}

	// ---- 结果集 ----
	ncol, _, err := readLenEnc(first, 0)
	if err != nil {
		return nil, err
	}
	cols := make([]string, ncol)
	types := make([]byte, ncol)
	flags := make([]uint16, ncol)
	for i := 0; i < ncol; i++ {
		def, err := c.readPacket()
		if err != nil {
			return nil, err
		}
		name, t, fl, err := parseColumnDef(def)
		if err != nil {
			return nil, err
		}
		cols[i] = name
		types[i] = t
		flags[i] = fl
	}
	// EOF（未启用 DEPRECATE_EOF）
	if err := c.skipEOF(); err != nil {
		return nil, err
	}
	rows := make([]map[string]any, 0, 16)
	for {
		pkt, err := c.readPacket()
		if err != nil {
			return nil, err
		}
		if len(pkt) > 0 && pkt[0] == 0xfe && len(pkt) < 9 {
			break // EOF = 行结束
		}
		if len(pkt) > 0 && pkt[0] == 0xff {
			return nil, parseErr(pkt)
		}
		row := make(map[string]any, ncol)
		p := 0
		for i := 0; i < ncol; i++ {
			if p >= len(pkt) {
				break
			}
			if pkt[p] == 0xfb { // NULL
				row[cols[i]] = nil
				p++
				continue
			}
			n, consumed, err := readLenEnc(pkt, p)
			if err != nil {
				return nil, err
			}
			p += consumed
			if p+n > len(pkt) {
				n = len(pkt) - p
			}
			raw := pkt[p : p+n]
			p += n
			row[cols[i]] = convertValue(raw, types[i], flags[i])
		}
		rows = append(rows, row)
	}
	return &result{rows: rows}, nil
}
