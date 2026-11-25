// 本文件由 mydb.go 按职责拆分而来（原文件超 200 行硬上限）。
package mydb

import (
	"errors"
	"fmt"
)

func (c *Conn) handshake() error {
	pkt, err := c.readPacket()
	if err != nil {
		return err
	}
	if len(pkt) > 0 && pkt[0] == 0xff {
		return parseErr(pkt)
	}
	// ---- 解析 HandshakeV10 ----
	if len(pkt) < 33 {
		return errors.New("mydb: short handshake")
	}
	p := 1
	// server version
	idx := indexByte(pkt, p, 0)
	if idx < 0 {
		return errors.New("mydb: bad handshake version")
	}
	p = idx + 1
	p += 4 // thread id
	salt := make([]byte, 0, 20)
	salt = append(salt, pkt[p:p+8]...)
	p += 8
	p++ // filler
	capsLo := uint32(pkt[p]) | uint32(pkt[p+1])<<8
	p += 2
	if p >= len(pkt) {
		return errors.New("mydb: server too old (no protocol 4.1)")
	}
	p++    // charset
	p += 2 // status
	capsHi := uint32(pkt[p]) | uint32(pkt[p+1])<<8
	p += 2
	caps := capsLo | capsHi<<16
	authLen := 0
	if p < len(pkt) {
		authLen = int(pkt[p])
		p++
	}
	p += 10 // reserved
	rest := authLen - 8 - 1
	if rest < 13 {
		rest = 13
	}
	if p+rest > len(pkt) {
		rest = len(pkt) - p
	}
	if rest > 0 {
		s := pkt[p : p+rest]
		salt = append(salt, trimNul(s)...)
		p += rest
	}
	plugin := "mysql_native_password"
	if caps&clientPluginAuth != 0 && p < len(pkt) {
		e := indexByte(pkt, p, 0)
		if e < 0 {
			e = len(pkt)
		}
		if e > p {
			plugin = string(pkt[p:e])
		}
	}
	if plugin != "mysql_native_password" {
		return fmt.Errorf("mydb: unsupported auth plugin %q", plugin)
	}
	if len(salt) > 20 {
		salt = salt[:20]
	}

	// ---- HandshakeResponse41 ----
	flags := clientLongPassword | clientFoundRows | clientLongFlag |
		clientProtocol41 | clientTransactions | clientSecureConn |
		clientMultiResults | clientPluginAuth
	if c.build.DBName != "" && caps&clientConnectWithDB != 0 {
		flags |= clientConnectWithDB
	}
	authResp := nativePassword(c.build.Pass, salt)

	buf := make([]byte, 0, 128)
	buf = appendU32(buf, flags)
	buf = appendU32(buf, 16*1024*1024) // max packet
	buf = append(buf, c.build.Charset)
	buf = append(buf, make([]byte, 23)...)
	buf = append(buf, []byte(c.build.User)...)
	buf = append(buf, 0)
	buf = append(buf, byte(len(authResp)))
	buf = append(buf, authResp...)
	if flags&clientConnectWithDB != 0 {
		buf = append(buf, []byte(c.build.DBName)...)
		buf = append(buf, 0)
	}
	buf = append(buf, []byte(plugin)...)
	buf = append(buf, 0)

	c.seq = 1
	if err := c.writePacket(buf); err != nil {
		return err
	}
	if err := c.finishAuth(salt); err != nil {
		return err
	}
	// 统一连接字符集为 utf8mb4，避免中文/emoji 乱码
	if _, _, err := c.exec("SET NAMES utf8mb4"); err != nil {
		return err
	}
	return nil
}

func (c *Conn) finishAuth(salt []byte) error {
	for {
		pkt, err := c.readPacket()
		if err != nil {
			return err
		}
		if len(pkt) == 0 {
			return errors.New("mydb: empty auth packet")
		}
		switch pkt[0] {
		case 0x00: // OK
			return nil
		case 0xff:
			return parseErr(pkt)
		case 0xfe: // AuthSwitchRequest
			// 服务器要求切换认证方式
			p := 1
			e := indexByte(pkt, p, 0)
			if e < 0 {
				return errors.New("mydb: bad auth switch")
			}
			plugin := string(pkt[p:e])
			p = e + 1
			newSalt := trimNul(pkt[p:])
			if len(newSalt) > 20 {
				newSalt = newSalt[:20]
			}
			if plugin != "mysql_native_password" {
				return fmt.Errorf("mydb: unsupported auth switch %q", plugin)
			}
			resp := nativePassword(c.build.Pass, newSalt)
			if err := c.writePacket(resp); err != nil {
				return err
			}
			continue
		default:
			return fmt.Errorf("mydb: unexpected auth packet 0x%02x", pkt[0])
		}
	}
}
