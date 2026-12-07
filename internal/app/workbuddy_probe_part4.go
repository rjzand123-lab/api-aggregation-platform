// 本文件由 workbuddy_probe.go 按职责拆分而来（原文件超 200 行硬上限）。
package app

import (
	"strconv"
)

// trimNumStr 浮点转字符串（去掉多余小数位）
func trimNumStr(f float64) string {
	if f == float64(int(f)) {
		return itoa(int(f))
	}
	return strconv.FormatFloat(f, 'f', -1, 64)
}

// workbuddyContextLen 从模型对象取「默认上下文窗口」
//
// 上游形状：contextWindow: {defaultLength: 300000, supportedLengths: [...]}
// 优先 defaultLength（产品实际用的窗口）；缺失时退回 maxInputTokens（理论上限）。
// 两者都没有则返回 0（= 未知，调用方跳过写入）。
func workbuddyContextLen(m map[string]any) int {
	if cw := mapOfAny(m["contextWindow"]); cw != nil {
		if n := intOf(cw, "defaultLength"); n > 0 {
			return n
		}
	}
	return intOf(m, "maxInputTokens")
}
