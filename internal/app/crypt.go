// 敏感字段加密（AES-256-GCM），与 PHP common/crypt.php 完全互通。
//
// 格式：v2: + base64(iv[12] + tag[16] + ciphertext)
// 密钥来源：站点内 .keys/enc.key（权限 600，nginx 已对该目录返回 404）。
//
// 关键兼容语义（与 PHP 一致）：
//   - 无 v2: 前缀 ⇒ 历史明文，原样返回（向后兼容）
//   - 密钥缺失或解密失败 ⇒ 返回空串，绝不把密文当明文发给上游
//   - 加密失败 ⇒ 报错（fail-closed），不允许把明文写库
package app

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"os"
	"strings"
)

// encKey 读取站内加密密钥（首次后缓存）；返回 32 字节原始密钥，缺失返回 nil
func (a *App) encKey() []byte {
	a.encKeyOnce.Do(func() {
		file := a.Cfg.Root + "/.keys/enc.key"
		raw, err := os.ReadFile(file)
		if err != nil {
			a.encKeyVal = nil
			return
		}
		s := strings.TrimSpace(string(raw))
		if s == "" {
			a.encKeyVal = nil
			return
		}
		sum := sha256.Sum256([]byte(s))
		a.encKeyVal = sum[:]
	})
	return a.encKeyVal
}

// EncAvailable 加密是否可用（供安装/健康检查）
func (a *App) EncAvailable() bool {
	return len(a.encKey()) == 32
}

// KeyDecrypt 解密敏感字段
func (a *App) KeyDecrypt(payload string) string {
	if payload == "" {
		return ""
	}
	if !strings.HasPrefix(payload, "v2:") {
		return payload // 旧明文，向后兼容
	}
	key := a.encKey()
	if len(key) != 32 {
		return "" // 密钥不可用：返回空串，避免把密文当明文发上游
	}
	raw, err := base64.StdEncoding.DecodeString(payload[3:])
	if err != nil || len(raw) < 29 {
		return ""
	}
	iv := raw[:12]
	tag := raw[12:28]
	ct := raw[28:]
	block, err := aes.NewCipher(key)
	if err != nil {
		return ""
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return ""
	}
	// Go 的 GCM 期望密文与 tag 拼接
	plain, err := gcm.Open(nil, iv, append(append([]byte{}, ct...), tag...), nil)
	if err != nil {
		return ""
	}
	return string(plain)
}

// KeyEncrypt 加密敏感字段（fail-closed：不可加密时返回错误，绝不落明文）
func (a *App) KeyEncrypt(plain string) (string, error) {
	if plain == "" {
		return "", nil
	}
	key := a.encKey()
	if len(key) != 32 {
		return "", errors.New("加密密钥不可用（.keys/enc.key 缺失或为空），已拒绝以明文保存敏感字段")
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return "", err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", err
	}
	iv := make([]byte, 12)
	if _, err := rand.Read(iv); err != nil {
		return "", err
	}
	sealed := gcm.Seal(nil, iv, []byte(plain), nil)
	// 拆成 ct + tag（GCM 输出末尾 16 字节是 tag）
	ct := sealed[:len(sealed)-16]
	tag := sealed[len(sealed)-16:]
	buf := make([]byte, 0, 12+16+len(ct))
	buf = append(buf, iv...)
	buf = append(buf, tag...)
	buf = append(buf, ct...)
	return "v2:" + base64.StdEncoding.EncodeToString(buf), nil
}

// SourceKeyPlain 取源密钥的可用明文（空 = 该密钥不可用，调用方应跳过）
func (a *App) SourceKeyPlain(keyRow map[string]any) string {
	return a.KeyDecrypt(strOf(keyRow, "key_value"))
}
