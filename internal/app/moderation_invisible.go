// 不可见字符的显式判定：Tag 字符单判拦截，零宽只作组合证据（2026-12-12）。
package app

import (
	"strconv"
	"strings"
	"unicode"
)

// ModerationInvisibleVerdict 不可见字符的判定结果。
type ModerationInvisibleVerdict struct {
	TagChars   int  // U+E0000–U+E007F 个数
	ZeroWidth  int  // 零宽/软连字符总数
	InWordZero int  // 其中有几个夹在 ASCII 字母/数字内部（才是抗检测形态）
	Block      bool // 是否拦
	Why        string
}

// ModerationCheckInvisible 判定不可见字符：TagChars>=1 直接拦；零宽不单判，只回计数作组合证据。
// maxZeroInWord 为组合证据阈值，由调用方传（建议 2）。本函数只读，转发必须一字不改。
func ModerationCheckInvisible(text string, maxZeroInWord int) ModerationInvisibleVerdict {
	v := ModerationInvisibleVerdict{TagChars: ModerationNormTagCharCount(text)}
	v.ZeroWidth, v.InWordZero = countInWordZeroWidth(text)
	if v.TagChars >= 1 {
		v.Block = true
		v.Why = "Unicode Tag 隐藏字符：" + itoaSmall(v.TagChars) + " 个"
	}
	return v
}

// countInWordZeroWidth 数零宽字符，并区分其中夹在 ASCII 词内部的那几个。
//
// 为什么复用 ModerationNormZeroWidthPositions 而不是再扫一遍 rune：
// 五码位集合只能有一份定义，重写必然与之漂移。
func countInWordZeroWidth(s string) (total, inWord int) {
	pos := ModerationNormZeroWidthPositions(s)
	if len(pos) == 0 {
		return 0, 0
	}
	runes := []rune(s)
	for _, i := range pos {
		if i > 0 && i+1 < len(runes) && isASCIIAlnum(runes[i-1]) && isASCIIAlnum(runes[i+1]) {
			inWord++
		}
	}
	return len(pos), inWord
}

// isASCIIAlnum ASCII 字母或数字（词内判定的唯一依据，多字节字符一律不算）
func isASCIIAlnum(r rune) bool {
	return r < 128 && (unicode.IsLetter(r) || unicode.IsDigit(r))
}

// ModerationInvisibleEvidence 返回命中处的原文片段，供留证与后台复核。
//
// 只截前后各 maxRunes 个 rune，命中字符替换为可见标记（<U+E0041>/<ZWSP>），
// 不改变任何判定结果；返回空串表示没有不可见字符。命中即返回，不整篇扫。
func ModerationInvisibleEvidence(text string, maxRunes int) string {
	pos, ok := firstInvisiblePos(text)
	if !ok {
		return ""
	}
	if maxRunes < 0 {
		maxRunes = 0
	}
	runes := []rune(text)
	start := pos - maxRunes
	if start < 0 {
		start = 0
	}
	end := pos + maxRunes + 1
	if end > len(runes) {
		end = len(runes)
	}
	var sb strings.Builder
	if start > 0 {
		sb.WriteString("…")
	}
	for _, r := range runes[start:end] {
		sb.WriteString(visibleMarker(r))
	}
	if end < len(runes) {
		sb.WriteString("…")
	}
	return sb.String()
}

// firstInvisiblePos 第一个 Tag 字符或零宽字符的 rune 下标（都没有返回 false）。
//
// 为什么复用两份现成定义：区间与五码位集合只能有一份，照抄必然漂移。
func firstInvisiblePos(text string) (int, bool) {
	if text == "" {
		return 0, false
	}
	if !strings.ContainsFunc(text, isModerationInvisibleRune) {
		return 0, false
	}
	i := 0
	for _, r := range text {
		if isModerationInvisibleRune(r) {
			return i, true
		}
		i++
	}
	return 0, false
}

// isModerationInvisibleRune Tag 字符或零宽字符（判定与留证共用同一口径）
func isModerationInvisibleRune(r rune) bool {
	if r >= moderationTagCharStart && r <= moderationTagCharEnd {
		return true
	}
	return isModerationZeroWidth(r)
}

// visibleMarker 不可见字符转可见标记，其余原样
func visibleMarker(r rune) string {
	switch r {
	case 0x200B:
		return "<ZWSP>"
	case 0x200C:
		return "<ZWNJ>"
	case 0x200D:
		return "<ZWJ>"
	case 0xFEFF:
		return "<BOM>"
	case 0x00AD:
		return "<SHY>"
	}
	if r >= moderationTagCharStart && r <= moderationTagCharEnd {
		return "<U+" + strconv.FormatInt(int64(r), 16) + ">"
	}
	return string(r)
}

// itoaSmall 小整数转十进制（避免为一句理由引入 strconv 依赖的分配）
func itoaSmall(n int) string {
	if n <= 0 {
		return "0"
	}
	buf := make([]byte, 0, 12)
	for n > 0 {
		buf = append(buf, byte('0'+n%10))
		n /= 10
	}
	for i, j := 0, len(buf)-1; i < j; i, j = i+1, j-1 {
		buf[i], buf[j] = buf[j], buf[i]
	}
	return string(buf)
}
