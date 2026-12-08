// Package password 实现零依赖的密码哈希：Argon2id（RFC 9106）与 bcrypt。
//
// 为什么手写：标准库不含 Argon2 与 bcrypt，而项目要求 0 外部依赖。
// 两者都有公开规范，且可用 PHP 的 password_hash/password_verify 作为 oracle
// 交叉验证（历史上曾以 password_test.go 与 PHP 双向比对，该测试文件按项目约定已删除）。
//
// 必须做到位的原因：数据库里已有 Argon2id 与 $2y$ bcrypt 混合存量
// （知识库：登录成功时把旧 bcrypt 懒迁移为 Argon2id），
// 任何参数偏差都会导致全部用户无法登录。
package password

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"strconv"
	"strings"
)

// ---------------------------------------------------------------- Argon2id

// Argon2Params Argon2id 参数
type Argon2Params struct {
	Memory      uint32 // KiB
	Iterations  uint32
	Parallelism uint8
	SaltLen     uint32
	KeyLen      uint32
}

// DefaultArgon2 PHP 8 PASSWORD_ARGON2ID 默认参数：
// m=65536 (64 MiB), t=4, p=1 —— 必须与 PHP 默认完全一致，
// 否则生成的 hash 上界不同（虽然 verify 只要参数从 hash 串解析即可）。
var DefaultArgon2 = Argon2Params{
	Memory:      65536,
	Iterations:  4,
	Parallelism: 1,
	SaltLen:     16,
	KeyLen:      32,
}

// HashArgon2id 生成 $argon2id$v=19$m=...,t=...,p=...$salt$hash
func HashArgon2id(password string) (string, error) {
	return HashArgon2idParams(password, DefaultArgon2)
}

// HashArgon2idParams 按指定参数生成
func HashArgon2idParams(password string, p Argon2Params) (string, error) {
	if p.Memory < 8 || p.Iterations < 1 || p.Parallelism < 1 {
		return "", errors.New("password: invalid argon2 params")
	}
	salt := make([]byte, p.SaltLen)
	if _, err := rand.Read(salt); err != nil {
		return "", err
	}
	key := argon2ID([]byte(password), salt, p)
	b64 := base64.RawStdEncoding
	return fmt.Sprintf("$argon2id$v=19$m=%d,t=%d,p=%d$%s$%s",
		p.Memory, p.Iterations, p.Parallelism,
		b64.EncodeToString(salt), b64.EncodeToString(key)), nil
}

// VerifyArgon2id 校验密码与 argon2id hash 是否匹配
func VerifyArgon2id(password, encoded string) (bool, error) {
	p, salt, want, err := decodeArgon2id(encoded)
	if err != nil {
		return false, err
	}
	got := argon2ID([]byte(password), salt, p)
	return subtle.ConstantTimeCompare(got, want) == 1, nil
}

// decodeArgon2id 解析标准编码串
func decodeArgon2id(encoded string) (Argon2Params, []byte, []byte, error) {
	var p Argon2Params
	parts := strings.Split(encoded, "$")
	// ["", "argon2id", "v=19", "m=...,t=...,p=...", salt, hash]
	if len(parts) != 6 || parts[1] != "argon2id" {
		return p, nil, nil, errors.New("password: not an argon2id hash")
	}
	if parts[2] != "v=19" {
		return p, nil, nil, fmt.Errorf("password: unsupported argon2 version %q", parts[2])
	}
	var m, t uint32
	var par uint8
	for _, kv := range strings.Split(parts[3], ",") {
		k, v, ok := strings.Cut(kv, "=")
		if !ok {
			return p, nil, nil, errors.New("password: bad argon2 params")
		}
		n, err := strconv.ParseUint(v, 10, 64)
		if err != nil {
			return p, nil, nil, err
		}
		switch k {
		case "m":
			m = uint32(n)
		case "t":
			t = uint32(n)
		case "p":
			par = uint8(n)
		}
	}
	p.Memory = m
	p.Iterations = t
	p.Parallelism = par
	b64 := base64.RawStdEncoding
	salt, err := b64.DecodeString(parts[4])
	if err != nil {
		return p, nil, nil, err
	}
	hash, err := b64.DecodeString(parts[5])
	if err != nil {
		return p, nil, nil, err
	}
	p.SaltLen = uint32(len(salt))
	p.KeyLen = uint32(len(hash))
	return p, salt, hash, nil
}

// ---------------------------------------------------------------- 统一入口

// HashInfo 解析后的哈希信息
type HashInfo struct {
	Algo    string // "argon2id" | "bcrypt"
	NeedsUpgrade bool
}

// Identify 识别哈希算法
func Identify(encoded string) (HashInfo, error) {
	switch {
	case strings.HasPrefix(encoded, "$argon2id$"):
		return HashInfo{Algo: "argon2id"}, nil
	case strings.HasPrefix(encoded, "$2y$"), strings.HasPrefix(encoded, "$2a$"), strings.HasPrefix(encoded, "$2b$"):
		return HashInfo{Algo: "bcrypt", NeedsUpgrade: true}, nil
	default:
		return HashInfo{}, errors.New("password: unknown hash format")
	}
}

// NeedsUpgrade 判断哈希串是否需要升级为当前算法。
//
// 标记就写在哈希串自己的开头：$argon2id$ 表示已是最新算法，直接跳过；
// $2y$/$2a$/$2b$ 是旧 bcrypt 存量，登录成功后升级。
// 无法识别的串返回 false——脏数据不自动改写，留给运维排查。
func NeedsUpgrade(encoded string) bool {
	info, err := Identify(encoded)
	if err != nil {
		return false
	}
	return info.NeedsUpgrade
}

// Verify 校验密码（自动识别算法）
func Verify(password, encoded string) (bool, error) {
	switch {
	case strings.HasPrefix(encoded, "$argon2id$"):
		return VerifyArgon2id(password, encoded)
	case strings.HasPrefix(encoded, "$2y$"), strings.HasPrefix(encoded, "$2a$"), strings.HasPrefix(encoded, "$2b$"):
		return VerifyBcrypt(password, encoded)
	default:
		return false, errors.New("password: unknown hash format")
	}
}
