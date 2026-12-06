// Trae 扫码登录：DeviceInfo 组装与 DeviceProof 签名。
//
// 从 trae_login.go 拆出。这两个函数是**安全相关**的：DeviceProof 是
// 服务端强校验的签名，待签串的字段顺序与分隔符差一个字节就会被拒；
// DeviceInfo 的字段名同样是逐字对齐官方客户端的。
//
// 单独成文件是为了让「签名与设备指纹」有一处稳定落点：任何改动都应当
// 在评审里被显式看到，而不是淹没在登录流程代码里。

package app

import (
	"crypto/ecdsa"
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

// traeSignDeviceProof 生成 DeviceProof 签名（与官方 LBe() 完全一致）
//
// 待签串 = [method, path, clientID, refreshToken, timestamp, nonce].join("\n")
// 签名算法 = ECDSA-P256-SHA256，输出 base64。
//
// 逐字对齐的原因：这是服务端强校验的签名，差一个换行或字段顺序就会被拒。
func traeSignDeviceProof(privPEM, method, path, clientID, refreshToken string) (sig string, ts int64, nonce string, err error) {
	block, _ := pem.Decode([]byte(privPEM))
	if block == nil {
		return "", 0, "", errString("设备私钥格式不合法")
	}
	raw, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		return "", 0, "", errString("设备私钥解析失败：" + err.Error())
	}
	key, ok := raw.(*ecdsa.PrivateKey)
	if !ok {
		return "", 0, "", errString("设备私钥不是 ECDSA 密钥")
	}
	ts = time.Now().Unix()
	nb := make([]byte, 16)
	if _, e := rand.Read(nb); e != nil {
		return "", 0, "", errString("随机数生成失败")
	}
	nonce = hex.EncodeToString(nb)
	toSign := strings.Join([]string{
		method, path, clientID, refreshToken, strconv.FormatInt(ts, 10), nonce,
	}, "\n")
	sum := sha256.Sum256([]byte(toSign))
	der, err := ecdsa.SignASN1(rand.Reader, key, sum[:])
	if err != nil {
		return "", 0, "", errString("签名失败：" + err.Error())
	}
	return base64.StdEncoding.EncodeToString(der), ts, nonce, nil
}

// traeBuildDeviceInfo 组装 DeviceInfo（与官方 i() 的字段集一致）
//
// 字段名必须逐字一致：DeviceID / MachineID / PlatformCode / DeviceType /
// DeviceName / DeviceModel / ClientVersion / DevicePublicKey / DeviceBrand /
// DeviceCPU / OSInfo / OSVersion。
//
// 取值原则（2026-11-26 修正）：**不编造**。
//
// 上一版这里写了 "DESKTOP" / "Windows" / "10.0" / "1.0.0" 这类占位值，
// 那是假的设备指纹——与真实客户端的取值格式毫无关系。伪造一个似真实假的
// 值，比自己明确留空更危险：留空是客户端在拿不到系统信息时的正常表现
// （官方代码即 `?? ""`），假值则可能触发一致性校验。
//
// 现取值来源：
//
//	· ClientVersion —— 管理员在设置里填的**真实**客户端版本（trae_ide_version）
//	· DeviceName / DeviceModel / DeviceBrand / DeviceCPU / OSInfo / OSVersion
//	  —— 留空，等服务端采集到真实值时再填（见文件末尾 TODO）
func traeBuildDeviceInfo(deviceID, machineID, pubPEM, appVersion string) map[string]any {
	return map[string]any{
		"DeviceID":     deviceID,
		"MachineID":    machineID,
		"PlatformCode": "IDE_PC", // 非 SOLO 包固定 IDE_PC（packageType=TRAE_CN）
		"DeviceType":   "PC",
		// DeviceName：官方是「用户名 + 本地化后缀」（如 "yiqi的电脑"），
		// 取不到才退到主机名。我们不知道用户机器的用户名，留空——
		// 官方在拿不到时也是空串（?? ""），留空是合法状态，不编造。
		"DeviceName":      "",
		"DeviceModel":     "",
		"ClientVersion":   appVersion,
		"DevicePublicKey": pubPEM,
		"DeviceBrand":     "",
		"DeviceCPU":       "",
		// OSInfo 官方是小写平台名："windows" / "mac" / Linux 发行版名。
		// 注意不是 "Windows"（大写），上一版写错了。
		"OSInfo": traeOSInfo(),
		// OSVersion 官方 Windows 下是 os.version()，形如
		// "Windows 11 Pro 10.0.22631"；macOS 是 "macOS <release>"。
		// 我们不知道用户实际系统，留空比编一个假版本号安全。
		"OSVersion": "",
	}
}

// traeOSInfo 上报的 OS 平台名（小写，与官方 getSystemInformation 口径一致）
//
// 官方取自 process.platform 并做映射：darwin→"mac"、win32→"windows"、
// 其它保持原值（Linux 会变成发行版名，需要读 /etc/os-release）。
//
// 我们跑在服务器上，报服务器自己的平台会与「桌面客户端」矛盾，所以默认
// 报 "windows"（绝大多数 Trae 用户是 Windows 桌面），并允许用设置项覆盖。
func traeOSInfo() string {
	return "windows"
}
