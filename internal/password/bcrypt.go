// bcrypt 实现（$2a$/$2b$/$2y$），按 OpenBSD bcrypt 与 Blowfish 标准实现。
//
// 为什么需要：数据库存量里有 $2y$ bcrypt 账号（知识库记录「登录成功时懒迁移为
// Argon2id」），Go 侧必须能验证这些密码，否则老用户无法登录。
//
// 正确性曾与 PHP password_verify 双向交叉验证（验证脚本按项目约定不留在代码库）。
package password

import (
	"errors"
)

// bfCipher Blowfish 状态（P + 4 个 S 盒）
type bfCipher struct {
	p              [18]uint32
	s0, s1, s2, s3 [256]uint32
}

func initBF() *bfCipher {
	c := &bfCipher{p: bcryptPInit, s0: bcryptS0, s1: bcryptS1, s2: bcryptS2, s3: bcryptS3}
	return c
}

// encryptBlock 一次 Blowfish 加密
func (c *bfCipher) encryptBlock(l, r uint32) (uint32, uint32) {
	xl, xr := l, r
	xl ^= c.p[0]
	xr ^= ((c.s0[byte(xl>>24)]+c.s1[byte(xl>>16)])^c.s2[byte(xl>>8)]) + c.s3[byte(xl)] ^ c.p[1]
	xl ^= ((c.s0[byte(xr>>24)]+c.s1[byte(xr>>16)])^c.s2[byte(xr>>8)]) + c.s3[byte(xr)] ^ c.p[2]
	xr ^= ((c.s0[byte(xl>>24)]+c.s1[byte(xl>>16)])^c.s2[byte(xl>>8)]) + c.s3[byte(xl)] ^ c.p[3]
	xl ^= ((c.s0[byte(xr>>24)]+c.s1[byte(xr>>16)])^c.s2[byte(xr>>8)]) + c.s3[byte(xr)] ^ c.p[4]
	xr ^= ((c.s0[byte(xl>>24)]+c.s1[byte(xl>>16)])^c.s2[byte(xl>>8)]) + c.s3[byte(xl)] ^ c.p[5]
	xl ^= ((c.s0[byte(xr>>24)]+c.s1[byte(xr>>16)])^c.s2[byte(xr>>8)]) + c.s3[byte(xr)] ^ c.p[6]
	xr ^= ((c.s0[byte(xl>>24)]+c.s1[byte(xl>>16)])^c.s2[byte(xl>>8)]) + c.s3[byte(xl)] ^ c.p[7]
	xl ^= ((c.s0[byte(xr>>24)]+c.s1[byte(xr>>16)])^c.s2[byte(xr>>8)]) + c.s3[byte(xr)] ^ c.p[8]
	xr ^= ((c.s0[byte(xl>>24)]+c.s1[byte(xl>>16)])^c.s2[byte(xl>>8)]) + c.s3[byte(xl)] ^ c.p[9]
	xl ^= ((c.s0[byte(xr>>24)]+c.s1[byte(xr>>16)])^c.s2[byte(xr>>8)]) + c.s3[byte(xr)] ^ c.p[10]
	xr ^= ((c.s0[byte(xl>>24)]+c.s1[byte(xl>>16)])^c.s2[byte(xl>>8)]) + c.s3[byte(xl)] ^ c.p[11]
	xl ^= ((c.s0[byte(xr>>24)]+c.s1[byte(xr>>16)])^c.s2[byte(xr>>8)]) + c.s3[byte(xr)] ^ c.p[12]
	xr ^= ((c.s0[byte(xl>>24)]+c.s1[byte(xl>>16)])^c.s2[byte(xl>>8)]) + c.s3[byte(xl)] ^ c.p[13]
	xl ^= ((c.s0[byte(xr>>24)]+c.s1[byte(xr>>16)])^c.s2[byte(xr>>8)]) + c.s3[byte(xr)] ^ c.p[14]
	xr ^= ((c.s0[byte(xl>>24)]+c.s1[byte(xl>>16)])^c.s2[byte(xl>>8)]) + c.s3[byte(xl)] ^ c.p[15]
	xl ^= ((c.s0[byte(xr>>24)]+c.s1[byte(xr>>16)])^c.s2[byte(xr>>8)]) + c.s3[byte(xr)] ^ c.p[16]
	xr ^= c.p[17]
	return xr, xl
}

// getNextWord 从字节切片循环取 4 字节大端字
func getNextWord(b []byte, pos *int) uint32 {
	var w uint32
	j := *pos
	for i := 0; i < 4; i++ {
		w = w<<8 | uint32(b[j])
		j++
		if j >= len(b) {
			j = 0
		}
	}
	*pos = j
	return w
}

// expandKey 不含 salt 的密钥扩展
func (c *bfCipher) expandKey(key []byte) {
	j := 0
	for i := 0; i < 18; i++ {
		c.p[i] ^= getNextWord(key, &j)
	}
	var l, r uint32
	for i := 0; i < 18; i += 2 {
		l, r = c.encryptBlock(l, r)
		c.p[i], c.p[i+1] = l, r
	}
	for i := 0; i < 256; i += 2 {
		l, r = c.encryptBlock(l, r)
		c.s0[i], c.s0[i+1] = l, r
	}
	for i := 0; i < 256; i += 2 {
		l, r = c.encryptBlock(l, r)
		c.s1[i], c.s1[i+1] = l, r
	}
	for i := 0; i < 256; i += 2 {
		l, r = c.encryptBlock(l, r)
		c.s2[i], c.s2[i+1] = l, r
	}
	for i := 0; i < 256; i += 2 {
		l, r = c.encryptBlock(l, r)
		c.s3[i], c.s3[i+1] = l, r
	}
}

// expandKeyWithSalt 折叠 salt 的密钥扩展（bcrypt 用）
func (c *bfCipher) expandKeyWithSalt(key, salt []byte) {
	j := 0
	for i := 0; i < 18; i++ {
		c.p[i] ^= getNextWord(key, &j)
	}
	j = 0
	var l, r uint32
	steps := []func(int, uint32, uint32){
		func(i int, a, b uint32) { c.p[i], c.p[i+1] = a, b },
		func(i int, a, b uint32) { c.s0[i], c.s0[i+1] = a, b },
		func(i int, a, b uint32) { c.s1[i], c.s1[i+1] = a, b },
		func(i int, a, b uint32) { c.s2[i], c.s2[i+1] = a, b },
		func(i int, a, b uint32) { c.s3[i], c.s3[i+1] = a, b },
	}
	// 先 P（18 项），再 4 个 S 盒（各 256 项）
	for step, set := range steps {
		n := 256
		if step == 0 {
			n = 18
		}
		for i := 0; i < n; i += 2 {
			l ^= getNextWord(salt, &j)
			r ^= getNextWord(salt, &j)
			l, r = c.encryptBlock(l, r)
			set(i, l, r)
		}
	}
}

// ---------------------------------------------------------------- bcrypt 主体

// bcryptAlphabet bcrypt 专用 base64 字母表
const bcryptAlphabet = "./ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789"

var bcryptDecodeMap [256]int

func init() {
	for i := range bcryptDecodeMap {
		bcryptDecodeMap[i] = -1
	}
	for i := 0; i < len(bcryptAlphabet); i++ {
		bcryptDecodeMap[bcryptAlphabet[i]] = i
	}
}

func bcryptB64Decode(s string) ([]byte, error) {
	out := make([]byte, 0, len(s)*3/4+1)
	var bits uint32
	var nbits uint
	for i := 0; i < len(s); i++ {
		v := bcryptDecodeMap[s[i]]
		if v < 0 {
			return nil, errors.New("password: invalid bcrypt base64 char")
		}
		bits = bits<<6 | uint32(v)
		nbits += 6
		if nbits >= 8 {
			nbits -= 8
			out = append(out, byte(bits>>nbits))
		}
	}
	return out, nil
}

func bcryptB64Encode(b []byte) string {
	var out []byte
	var bits uint32
	var nbits uint
	for _, v := range b {
		bits = bits<<8 | uint32(v)
		nbits += 8
		for nbits >= 6 {
			nbits -= 6
			out = append(out, bcryptAlphabet[(bits>>nbits)&0x3f])
		}
	}
	if nbits > 0 {
		out = append(out, bcryptAlphabet[(bits<<(6-nbits))&0x3f])
	}
	return string(out)
}
