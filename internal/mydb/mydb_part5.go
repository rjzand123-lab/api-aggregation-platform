// 本文件由 mydb.go 按职责拆分而来（原文件超 200 行硬上限）。
package mydb

import (
	"errors"
	"fmt"
	"io"
)

func (c *Conn) skipEOF() error {
	pkt, err := c.readPacket()
	if err != nil {
		return err
	}
	if len(pkt) > 0 && pkt[0] == 0xff {
		return parseErr(pkt)
	}
	return nil
}

func parseColumnDef(pkt []byte) (string, byte, uint16, error) {
	if len(pkt) < 6 {
		return "", 0, 0, errors.New("mydb: short column def")
	}
	p := 0
	for i := 0; i < 4; i++ { // catalog(0x03 'def'), schema, table, org_table
		n, consumed, err := readLenEnc(pkt, p)
		if err != nil {
			return "", 0, 0, err
		}
		p += consumed + n
	}
	// name
	n, consumed, err := readLenEnc(pkt, p)
	if err != nil {
		return "", 0, 0, err
	}
	p += consumed
	if p+n > len(pkt) {
		return "", 0, 0, errors.New("mydb: bad column name")
	}
	name := string(pkt[p : p+n])
	p += n
	// org_name
	n2, consumed2, err := readLenEnc(pkt, p)
	if err != nil {
		return "", 0, 0, err
	}
	p += consumed2 + n2
	p++ // 0x0c 长度标记
	if p >= len(pkt) {
		return name, typeString, 0, nil
	}
	p += 2 // charset
	p += 4 // column length
	if p >= len(pkt) {
		return name, typeString, 0, nil
	}
	colType := pkt[p]
	p++
	if p+2 <= len(pkt) {
		fl := uint16(pkt[p]) | uint16(pkt[p+1])<<8
		return name, colType, fl, nil
	}
	return name, colType, 0, nil
}

func parseOK(pkt []byte) (affected int64, lastID int64, status uint16, warnings uint16, msg string) {
	p := 1
	a, c1, _ := readLenEnc(pkt, p)
	p += c1
	l, c2, _ := readLenEnc(pkt, p)
	p += c2
	if p+2 <= len(pkt) {
		status = uint16(pkt[p]) | uint16(pkt[p+1])<<8
		p += 2
	}
	if p+2 <= len(pkt) {
		warnings = uint16(pkt[p]) | uint16(pkt[p+1])<<8
		p += 2
	}
	if p < len(pkt) {
		msg = string(pkt[p:])
	}
	return int64(a), int64(l), status, warnings, msg
}

func parseErr(pkt []byte) error {
	if len(pkt) < 3 {
		return errors.New("mydb: malformed error packet")
	}
	code := int(uint16(pkt[1]) | uint16(pkt[2])<<8)
	msg := ""
	if len(pkt) > 3 {
		s := pkt[3:]
		if len(s) > 6 && s[0] == '#' {
			s = s[6:]
		}
		msg = string(s)
	}
	return &Err{Code: code, Message: msg}
}

// Err MySQL 服务端错误
type Err struct {
	Code    int
	Message string
}

func (e *Err) Error() string {
	return fmt.Sprintf("mydb: error %d: %s", e.Code, e.Message)
}

// ---------------------------------------------------------------- 编码工具

func readLenEnc(b []byte, p int) (int, int, error) {
	if p >= len(b) {
		return 0, 0, io.ErrUnexpectedEOF
	}
	switch b[p] {
	case 0xfc:
		if p+3 > len(b) {
			return 0, 0, io.ErrUnexpectedEOF
		}
		return int(b[p+1]) | int(b[p+2])<<8, 3, nil
	case 0xfd:
		if p+4 > len(b) {
			return 0, 0, io.ErrUnexpectedEOF
		}
		return int(b[p+1]) | int(b[p+2])<<8 | int(b[p+3])<<16, 4, nil
	case 0xfe:
		if p+9 > len(b) {
			return 0, 0, io.ErrUnexpectedEOF
		}
		v := uint64(0)
		for i := 0; i < 8; i++ {
			v |= uint64(b[p+1+i]) << (8 * i)
		}
		return int(v), 9, nil
	case 0xfb:
		return 0, 1, nil
	default:
		return int(b[p]), 1, nil
	}
}

func appendU32(b []byte, v uint32) []byte {
	return append(b, byte(v), byte(v>>8), byte(v>>16), byte(v>>24))
}

func indexByte(b []byte, from int, target byte) int {
	for i := from; i < len(b); i++ {
		if b[i] == target {
			return i
		}
	}
	return -1
}

func trimNul(b []byte) []byte {
	for i, v := range b {
		if v == 0 {
			return b[:i]
		}
	}
	return b
}
