// 反代设备号：Trae 的特例（x-device-id 必须是 16 位纯数字）。
//
// 从 trae_part4.go 拆出（该文件当时 238 行，而豁免声明写的是 220 行）：
// 「构造一条 Trae 请求」与「给某个账号取一个稳定的设备号」是两件事——
// 后者被主链路（trae.go）、反代账号表（relaydevice.go）、签到换号三处复用，
// 与请求 payload 无关。
//
// 与 trae_device.go 的分工：那里是**扫码登录时生成**一次性的设备身份
// （keypair / PKCE / random deviceId / machineId），这里是从覆盖档或本机盐
// **为已存在的账号派生**设备号。
package app

import (
	"crypto/sha256"
	"strings"
)

// relayDeviceTrae Trae 设备号：16 位纯数字
//
// 取值优先级（2026-11-25 改造，与 WorkBuddy 同一套机制）：
//  1. relay_account_state 里的覆盖档（后台「更换设备」按钮随机写入的）
//  2. 按本机盐 + userId 确定性派生（默认，无需任何配置）
//
// 为什么要读覆盖档：Trae 上游把 deviceId 当风控维度，且「一台设备通常只签
// 一个账号」。多个账号从同一台桌面机导出时凭据里的 deviceId 完全相同，
// 上游看到的就是「一台设备反复换号」。派生值能让每个账号互不相同，但一旦
// 某个账号被上游标记，唯一出路就是给它换一组干净的设备号——而改本机盐会
// 连带所有账号一起变（等于全站换设备，风险更大）。所以这里必须支持
// 按账号覆盖。
//
// 覆盖档的写入走 relay_device_reset 路由（见 adminrelayaccount.go），
// 它调用 NewRelayDevicePair 生成 36 位十六进制——对 Trae 要再压成 16 位
// 纯数字，见 traeDigitsFromHex。
func (a *App) relayDeviceTrae(accountKey string) string {
	// ① 账号级覆盖优先
	if ov := a.relayDeviceOverride(accountKey); ov != nil {
		// 覆盖档里已经是合法的 16 位纯数字 → 直接用，不要再哈希一次。
		//
		// 这一步是「签到换号写回」能生效的前提：签到换出的新号是 16 位数字，
		// 写回覆盖档后若还被 traeDigitsFromHex 二次哈希，读出来就变成了
		// 另一个号——写回等于白写，下次照样撞 9074。
		if traeCheckinDeviceValid(ov[0]) {
			return ov[0]
		}
		if d := traeDigitsFromHex(ov[0]); d != "" {
			return d
		}
	}
	// ② 默认派生
	hexStr := a.relayDeviceDigest("trae", accountKey)
	return traeDigitsFromHex(hexStr)
}

// traeDigitsFromHex 把任意十六进制串压成 16 位纯数字
//
// 上游只接受纯数字的 x-device-id，而设备号覆盖档存的是 36 位十六进制
// （WorkBuddy 的形状），派生值也是十六进制。这里必须做一次**有损但均匀**的
// 压缩，不能简单筛出数字字符——
//
// 曾经的写法是「抽取其中的数字字符、不足 16 位就自我重复」，实测会碰撞：
//
//	0a1b2c3d4e5f6789aaaa → 0123456789012345
//	0a1b2c3d4e5f6789bbbb → 0123456789012345   ← 只差尾部，数字前缀完全相同
//
// 十六进制串里数字字符只占约 5/8，前 16 个数字字符往往落在前缀内，于是
// 大量不同账号得到同一个设备号——恰恰制造出「一台设备多账号」这个我们要
// 消除的风控特征。改为对整串做 sha256 再取十进制数字，任意位置的差异都会
// 均匀扩散到全部 16 位。
func traeDigitsFromHex(hexStr string) string {
	s := strings.TrimSpace(hexStr)
	if s == "" {
		return ""
	}
	sum := sha256.Sum256([]byte(s))
	// 把摘要的每个字节映射成 0-9，凑满 16 位
	out := make([]byte, 0, 16)
	for _, b := range sum {
		out = append(out, byte('0'+b%10))
		if len(out) == 16 {
			break
		}
	}
	return string(out)
}
