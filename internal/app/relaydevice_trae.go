// 反代设备号：Trae 的特例（x-device-id 必须是 16 位纯数字）。
package app

import (
	"crypto/sha256"
	"strings"
)

// relayDeviceTrae Trae 设备号：16 位纯数字
func (a *App) relayDeviceTrae(accountKey string) string {
	// ① 账号级覆盖优先
	if ov := a.relayDeviceOverride(accountKey); ov != nil {
		// 覆盖档里已经是合法的 16 位纯数字就直接用，避免二次哈希让签到写回失效。
		if d := traeNormalizeDeviceID(ov[0]); d != "" {
			return d
		}
	}
	// ② 默认派生
	hexStr := a.relayDeviceDigest("trae", accountKey)
	return traeDigitsFromHex(hexStr)
}

// traeNormalizeDeviceID 把任意设备号归一成上游实际接收的 16 位纯数字
func traeNormalizeDeviceID(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	if traeCheckinDeviceValid(s) {
		return s
	}
	return traeDigitsFromHex(s)
}

// traeDigitsFromHex 把任意十六进制串压成 16 位纯数字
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
