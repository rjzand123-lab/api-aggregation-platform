// 本文件由 qoder_sign.go 按职责拆分而来（原文件超 200 行硬上限）。
package app

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"net/url"
	"strings"
)

// QoderNeedsRefresh 距过期不足阈值（或有效期未知）时判定需要续期
func QoderNeedsRefresh(c *QoderCredential) bool {
	if c == nil || c.ExpiresAtMs <= 0 {
		return false
	}
	return c.ExpiresAtMs-nowMs() < QoderRefreshAheadMs
}

// QoderUUID4 生成 RFC4122 v4 UUID（COSY 的 requestId / machineId / aesKey 都用它）
func QoderUUID4() string {
	var b [16]byte
	if _, err := randRead(b[:]); err != nil {
		return ""
	}
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	h := hex.EncodeToString(b[:])
	return h[0:8] + "-" + h[8:12] + "-" + h[12:16] + "-" + h[16:20] + "-" + h[20:32]
}

// QoderSigPath 签名路径：pathname 去掉前导 /algo，不含 query
func QoderSigPath(rawURL string) string {
	u, err := url.Parse(rawURL)
	if err != nil {
		return ""
	}
	p := u.Path
	if strings.HasPrefix(p, "/algo") {
		return p[5:]
	}
	return p
}

// QoderMachineOS 机器平台串（SDK 按 arch/os 拼，照抄）
func QoderMachineOS() string { return "x86_64_linux" }

// QoderEncodeBody Encode=1 请求体编码：标准 base64 → 字母表重映射 → 三段块旋转。
//
// 返回值直接作为请求体字节（参与签名与 Bodyhash）。
func QoderEncodeBody(plain string) string {
	std := base64.StdEncoding.EncodeToString([]byte(plain))
	n := len(std)
	a := n / 3

	// 字母表映射表
	var table [256]byte
	for i := 0; i < 64; i++ {
		table[qoderStdAlphabet[i]] = qoderEncAlphabet[i]
	}
	table['='] = '$'

	var sb strings.Builder
	sb.Grow(n)
	// 尾段：std[n-a : n]
	for i := n - a; i < n; i++ {
		sb.WriteByte(table[std[i]])
	}
	// 中段：std[a : n-a]
	for i := a; i < n-a; i++ {
		sb.WriteByte(table[std[i]])
	}
	// 首段：std[0 : a]
	for i := 0; i < a; i++ {
		sb.WriteByte(table[std[i]])
	}
	return sb.String()
}

// QoderEncryptIdentity 加密身份块：AES-128-CBC(userInfo) + RSA(aesKey)
//
// 返回 (infoB64, cosyKeyB64)。
func QoderEncryptIdentity(uid, token string) (string, string, error) {
	uuid := QoderUUID4()
	if uuid == "" {
		return "", "", fmt.Errorf("qoder 生成 UUID 失败")
	}
	// 临时 AES key：uuid 去横线取前 16 字符，同时作为 key 与 iv（与官方客户端一致）
	aesKey := strings.ReplaceAll(uuid, "-", "")[:16]

	userInfo, err := json.Marshal(map[string]any{
		"uid":                  uid,
		"security_oauth_token": token,
		"name":                 "",
		"aid":                  "",
		"email":                "",
	})
	if err != nil {
		return "", "", err
	}
	block, err := aes.NewCipher([]byte(aesKey))
	if err != nil {
		return "", "", err
	}
	// PKCS7 填充
	padLen := aes.BlockSize - len(userInfo)%aes.BlockSize
	padded := make([]byte, len(userInfo)+padLen)
	copy(padded, userInfo)
	for i := len(userInfo); i < len(padded); i++ {
		padded[i] = byte(padLen)
	}
	infoRaw := make([]byte, len(padded))
	cipher.NewCBCEncrypter(block, []byte(aesKey)).CryptBlocks(infoRaw, padded)

	pub, err := qoderRSAPublicKey()
	if err != nil {
		return "", "", err
	}
	enc, err := rsa.EncryptPKCS1v15(rand.Reader, pub, []byte(aesKey))
	if err != nil {
		return "", "", err
	}
	return base64.StdEncoding.EncodeToString(infoRaw), base64.StdEncoding.EncodeToString(enc), nil
}

// qoderRSAPublicKey 解析内置公钥（懒解析，避免每次请求都 PEM 解码）
func qoderRSAPublicKey() (*rsa.PublicKey, error) {
	block, _ := pem.Decode([]byte(QoderRSAPublicKey))
	if block == nil {
		return nil, fmt.Errorf("qoder 公钥解析失败")
	}
	key, err := x509.ParsePKIXPublicKey(block.Bytes)
	if err != nil {
		return nil, fmt.Errorf("qoder 公钥解析失败: %w", err)
	}
	pub, ok := key.(*rsa.PublicKey)
	if !ok {
		return nil, fmt.Errorf("qoder 公钥类型不是 RSA")
	}
	return pub, nil
}
