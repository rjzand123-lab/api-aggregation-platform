// 待扫文本的引用截断：多层引用转发会让总量随层数线性放大（2026-12-12）。
package app

import "strings"

// ModerationTruncateForScan 把待扫文本压到 moderationTruncationBudget 以内：只削尾部，前缀逐字保留。
// ModerationAllText 本身不截断；截断标记用 \x00 开头，理由同 moderationExtraTruncatedMark。
func ModerationTruncateForScan(s string) string {
	if len(s) <= moderationTruncationBudget {
		return s
	}
	cut := moderationTruncationBudget
	for cut > 0 && !utf8RuneStart(s[cut]) {
		cut--
	}
	return s[:cut] + moderationExtraTruncatedMark
}

// hasModerationSuffix 供测试与调用方确认文本是否被截断过
func hasModerationSuffix(s string) bool {
	return strings.HasSuffix(s, moderationExtraTruncatedMark)
}
