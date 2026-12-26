// 反代设备号：Trae 的特例（x-device-id 必须是 16 位纯数字）。
package app

import (
	"crypto/sha256"
	"strconv"
	"strings"
)

// traeDeviceIDUnsafeMin Trae 上游对 device_id 的数值上限（不含）
//
// 实测（源 66 / 980）device_id ≥ 4503599627370495（2^52-1）时，上游在推理
// 阶段返回 4011「exceeded the rate limit」；≤ 4503599627370494 全部正常。
// 所有生成/归一化路径都必须把值压在这个上限以下，否则会表现为账号被限流。
const traeDeviceIDUnsafeMin int64 = 4503599627370495

// traeDeviceIDInRange 设备号形状合法且低于上游数值上限
func traeDeviceIDInRange(s string) bool {
	if !traeCheckinDeviceValid(s) {
		return false
	}
	n, err := strconv.ParseInt(s, 10, 64)
	if err != nil {
		return false
	}
	return n > 0 && n < traeDeviceIDUnsafeMin
}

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
	if traeDeviceIDInRange(s) {
		return s
	}
	return traeDigitsFromHex(s)
}

// traeDigitsFromHex 把任意十六进制串压成 16 位纯数字（保证低于上游上限）
func traeDigitsFromHex(hexStr string) string {
	s := strings.TrimSpace(hexStr)
	if s == "" {
		return ""
	}
	// 先按原算法取值：范围内保持不变（避免已有账号的设备号漂移）；
	// 越界时加盐重新哈希，直到落入安全区间。
	for salt := 0; ; salt++ {
		input := s
		if salt > 0 {
			input = s + "|" + strconv.Itoa(salt)
		}
		sum := sha256.Sum256([]byte(input))
		// 把摘要的每个字节映射成 0-9，凑满 16 位
		out := make([]byte, 0, 16)
		for _, b := range sum {
			out = append(out, byte('0'+b%10))
			if len(out) == 16 {
				break
			}
		}
		d := string(out)
		if traeDeviceIDInRange(d) {
			return d
		}
	}
}
