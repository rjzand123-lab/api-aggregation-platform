// Trae 扫码登录：设备身份生成（纯计算，只依赖 crypto/rand 与设置项）。
// 官方 refreshToken 绑定签发设备，故这些值必须由本地生成并持久化。

package app

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/pem"
	"strconv"
	"strings"
	"time"
)

// traePluginVersion 授权页要求的 plugin_version（官方取 tronBuildVersion）。
// 做成 settings.trae_plugin_version 配置项，避免客户端升级后扫码失效。
func traePluginVersion(a *App) string {
	v := strings.TrimSpace(a.SettingGet("trae_plugin_version", ""))
	if v == "" {
		// 兜底用已知的 CN 稳定版值，避免空参数被授权页判非法
		v = "2.3.106768"
	}
	return v
}

// traeMachineID 生成 MachineID（64 位 hex）：随机字节的 SHA256，
// 形状与官方（主网卡 MAC 的 SHA256）一致且每账号互不相同。
func traeMachineID() string {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		b = []byte(strconv.FormatInt(time.Now().UnixNano(), 10))
	}
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

// traeDeviceDigits 生成 16 位纯数字 DeviceID（与官方 ahaDeviceService 一致）。
// 用 crypto/rand 保证账号间不同；与 MachineID 是两个不同维度。
func traeDeviceDigits() string {
	for i := 0; i < 64; i++ {
		b := make([]byte, 16)
		if _, err := rand.Read(b); err != nil {
			break
		}
		out := make([]byte, 16)
		for j := 0; j < 16; j++ {
			out[j] = '0' + b[j]%10
		}
		if d := string(out); traeDeviceIDInRange(d) {
			return d
		}
	}
	// 随机源不可用或连续落到越界区：退回时间戳派生，保证 16 位且安全
	return traeDigitsFromHex(strconv.FormatInt(time.Now().UnixNano(), 10))
}

// traeNewKeyPair 生成 P-256 密钥对（与官方 MBe() 一致）
//
// 返回 (privateKeyPEM, publicKeyPEM)。私钥 pkcs8 / 公钥 spki，均为 PEM。
func traeNewKeyPair() (privPEM, pubPEM string, err error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return "", "", err
	}
	derPriv, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return "", "", err
	}
	derPub, err := x509.MarshalPKIXPublicKey(&key.PublicKey)
	if err != nil {
		return "", "", err
	}
	privPEM = string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: derPriv}))
	pubPEM = string(pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: derPub}))
	return privPEM, pubPEM, nil
}

// traePKCE 生成 PKCE verifier/challenge（S256，与官方 $Be() 一致）
func traePKCE() (verifier, challenge string) {
	b := make([]byte, 48)
	if _, err := rand.Read(b); err != nil {
		// 随机源不可用：用时间戳兜底（PKCE 只需一次性且不可预测）
		b = []byte(strconv.FormatInt(time.Now().UnixNano(), 10))
	}
	verifier = base64.RawURLEncoding.EncodeToString(b)
	sum := sha256.Sum256([]byte(verifier))
	challenge = base64.RawURLEncoding.EncodeToString(sum[:])
	return verifier, challenge
}
