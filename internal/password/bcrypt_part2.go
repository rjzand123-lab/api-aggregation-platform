// 本文件由 bcrypt.go 按职责拆分而来（原文件超 200 行硬上限）。
package password

import (
	"crypto/rand"
	"crypto/subtle"
	"errors"
	"strconv"
)

// bcryptCore 计算 bcrypt 的 23 字节输出
func bcryptCore(password string, salt []byte, cost int) []byte {
	// key 以 NUL 结尾，超过 72 字节截断（bcrypt 历史限制）
	key := append([]byte(password), 0)
	if len(key) > 72 {
		key = key[:72]
	}
	c := initBF()
	c.expandKeyWithSalt(key, salt)
	rounds := 1 << uint(cost)
	for i := 0; i < rounds; i++ {
		c.expandKey(key)
		c.expandKey(salt)
	}
	// 加密 "OrpheanBeholderScryDoubt"
	ctext := []byte("OrpheanBeholderScryDoubt")
	var data [24]byte
	copy(data[:], ctext)
	for i := 0; i < 24; i += 8 {
		var l, r uint32
		for k := 0; k < 4; k++ {
			l = l<<8 | uint32(data[i+k])
			r = r<<8 | uint32(data[i+4+k])
		}
		for k := 0; k < 64; k++ {
			l, r = c.encryptBlock(l, r)
		}
		data[i] = byte(l >> 24)
		data[i+1] = byte(l >> 16)
		data[i+2] = byte(l >> 8)
		data[i+3] = byte(l)
		data[i+4] = byte(r >> 24)
		data[i+5] = byte(r >> 16)
		data[i+6] = byte(r >> 8)
		data[i+7] = byte(r)
	}
	return data[:23]
}

// bcryptCost 解析 hash 串中的 cost
func bcryptCost(hash string) (int, error) {
	if len(hash) < 7 {
		return 0, errors.New("password: bcrypt hash too short")
	}
	c, err := strconv.Atoi(hash[4:6])
	if err != nil {
		return 0, errors.New("password: bad bcrypt cost")
	}
	if c < 4 || c > 31 {
		return 0, errors.New("password: bcrypt cost out of range")
	}
	return c, nil
}

// VerifyBcrypt 校验 bcrypt 密码
func VerifyBcrypt(password, encoded string) (bool, error) {
	cost, err := bcryptCost(encoded)
	if err != nil {
		return false, err
	}
	if len(encoded) < 29 {
		return false, errors.New("password: bcrypt hash too short")
	}
	// $2y$NN$ + 22 字符 salt + 31 字符 hash
	rawSalt, err := bcryptB64Decode(encoded[7:29])
	if err != nil {
		return false, err
	}
	if len(rawSalt) < 16 {
		return false, errors.New("password: bad bcrypt salt")
	}
	want, err := bcryptB64Decode(encoded[29:])
	if err != nil {
		return false, err
	}
	got := bcryptCore(password, rawSalt[:16], cost)
	if len(want) != len(got) {
		return false, nil
	}
	return subtle.ConstantTimeCompare(got, want) == 1, nil
}

// HashBcrypt 生成 bcrypt hash（兼容迁移期，新密码一律用 Argon2id）
func HashBcrypt(password string, cost int) (string, error) {
	if cost < 4 || cost > 31 {
		return "", errors.New("password: invalid bcrypt cost")
	}
	salt := make([]byte, 16)
	if _, err := rand.Read(salt); err != nil {
		return "", err
	}
	raw := bcryptCore(password, salt, cost)
	costStr := "0" + strconv.Itoa(cost)
	if cost >= 10 {
		costStr = strconv.Itoa(cost)
	}
	// bcrypt 的导出串：salt 22 字符 + hash 31 字符（去掉 raw 的最后 1 字节）
	return "$2y$" + costStr + "$" + bcryptB64Encode(salt) + bcryptB64Encode(raw), nil
}
