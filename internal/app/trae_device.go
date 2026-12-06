// Trae 扫码登录：设备身份的生成（纯计算，不碰 App 状态）。
//
// 从 trae_login.go 拆出。设备身份是 Trae 长期续期能力的基础：官方
// refreshToken 绑定签发时的设备，因此这套值必须由我们生成并持久化。
//
// 为什么单独成文件：这几个函数只依赖 crypto/rand 与设置项，没有任何
// HTTP / Redis 依赖，与「登录流程」的时序无关，混在一起会让流程文件
// 被纯工具函数撑爆。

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

// traePluginVersion 授权页要求的 plugin_version
//
// 官方取 product.json 的 tronBuildVersion（CN 版 3.4.24 对应 "2.3.106768"），
// 不是 "local"——"local" 只在源码/dev 环境出现。
//
// 做成配置项（settings.trae_plugin_version）而不是硬编码：客户端升级后
// 这个值会变，而写死会让扫码在某次客户端更新后突然失效。
func traePluginVersion(a *App) string {
	v := strings.TrimSpace(a.SettingGet("trae_plugin_version", ""))
	if v == "" {
		// 兜底用已知的 CN 稳定版值，避免空参数被授权页判非法
		v = "2.3.106768"
	}
	return v
}

// traeMachineID 生成 MachineID（64 位 hex）
//
// 官方取值：SHA256(主网卡 MAC) 的 hex 串，首次算完写进 storage.json 的
// telemetry.machineId 后不再变（见客户端 vs/base/node/id.js 的 Vx/vIe）。
// 取不到 MAC 时官方退化为随机 UUID。
//
// 我们拿不到用户机器的 MAC，也不该去拿——所以用随机字节做 SHA256，
// 得到的**形状**与官方完全一致（64 位小写 hex），且每个账号互不相同。
// 这比上一版「16 位纯数字」正确得多：上一版把 MachineID 和 DeviceID
// 混成同一个形状，与官方语义不符。
func traeMachineID() string {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		b = []byte(strconv.FormatInt(time.Now().UnixNano(), 10))
	}
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

// traeDeviceDigits 生成 16 位纯数字设备标识（DeviceID）
//
// 形状与官方 ahaDeviceService 产出的 deviceId 一致（纯数字、16 位）。
// 用 crypto/rand：不同账号必须不同，否则又变成「一台设备多账号」。
//
// 注意 DeviceID 与 MachineID 是**两个不同维度**（官方代码里
// getDeviceId() 与 this.g.machineId 分别取值）：
//   - DeviceID  16 位纯数字，来自 ahaDeviceService
//   - MachineID SHA256(主网卡 MAC) 的 64 位 hex，见 traeMachineID
func traeDeviceDigits() string {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		// 随机源不可用：退回时间戳派生，保证形状合法（极罕见路径）
		return strconv.FormatInt(time.Now().UnixNano()%1e16, 10)
	}
	out := make([]byte, 16)
	for i := 0; i < 16; i++ {
		out[i] = '0' + b[i]%10
	}
	return string(out)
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
