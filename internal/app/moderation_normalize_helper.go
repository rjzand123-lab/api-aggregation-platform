// 内容安全归一化的统一入口：一段文本的匹配副本、隐藏字符检出（2026-12-12）。
package app

import "strings"

// ModerationNormForms 一段文本的归一化匹配副本。原文永不修改。
//
// 为什么需要：squashText、risk.Normalize、骨架匹配的手写版各自算一遍，
// 语义已经飘移。调用方统一拿这一个结构体，避免同一个词在两处判定不一致。
type ModerationNormForms struct {
	Low    string // 仅小写
	Squash string // 小写 + 压平（去空格标点，换行映射为 \x00）
	Leet   string // Squash + 字符替换（0→o 1→i 3→e @→a $→s）
}

// ModerationNormFormsOf 计算三种匹配形态，纯函数、原文不变。
//
// 为什么不在这里再写一遍压平：squashText 把换行映射成 \x00 的约定是
// 「消息边界」语义，重写一份必然与之漂移，命中规则就会在长文本上出错。
func ModerationNormFormsOf(s string) ModerationNormForms {
	low := strings.ToLower(s)
	return ModerationNormForms{
		Low:    low,
		Squash: squashText(low),
		Leet:   squashText(leetText(low)),
	}
}

// moderationTagCharStart/End Unicode Tag 字符（U+E0000–U+E007F）区间
const (
	moderationTagCharStart = 0xE0000
	moderationTagCharEnd   = 0xE007F
)

// ModerationNormTagCharCount 返回文本里 Unicode Tag 字符的个数。
//
// 为什么单独算：这类字符渲染时不可见（emoji 标签序列的私用区），但模型
// 能读到，唯一工程用途是往正常文字里夹隐藏指令。这是**显式处置**——判定
// 逻辑要按次数计分、留证要能解释拦截原因，不能靠压平顺手丢掉就算完。
func ModerationNormTagCharCount(s string) int {
	n := 0
	for _, r := range s {
		if r >= moderationTagCharStart && r <= moderationTagCharEnd {
			n++
		}
	}
	return n
}

// ModerationNormStripTagChars 返回删掉 Tag 字符后的文本，供留证展示。
//
// 绝不用于转发：删掉隐藏字符再发上游，等于替攻击者把「夹带」这一步洗白了，
// 上游看到的是一段干净文本，事后无法复现他到底夹了什么。
func ModerationNormStripTagChars(s string) string {
	if ModerationNormTagCharCount(s) == 0 {
		return s
	}
	var sb strings.Builder
	sb.Grow(len(s))
	for _, r := range s {
		if r >= moderationTagCharStart && r <= moderationTagCharEnd {
			continue
		}
		sb.WriteRune(r)
	}
	return sb.String()
}

// ModerationNormZeroWidthPositions 返回零宽/软连字符在原字符串 rune 下标上的位置。
//
// 为什么返回下标而不是布尔：单独的零宽字符本身无害（复制粘贴、emoji 组合都会带），
// 只有夹在 ASCII 词内部才是拆字绕过（ig\u200bnore），判断需要位置，交给调用方。
// code points: 0x200B,0x200C,0x200D,FEFF,00AD。
func ModerationNormZeroWidthPositions(s string) []int {
	if !strings.ContainsFunc(s, isModerationZeroWidth) {
		return nil
	}
	out := make([]int, 0, 4)
	i := 0
	for _, r := range s {
		if isModerationZeroWidth(r) {
			out = append(out, i)
		}
		i++
	}
	return out
}

// isModerationZeroWidth 零宽字符与软连字符（五个 code point，不多收）
func isModerationZeroWidth(r rune) bool {
	switch r {
	case 0x200B, 0x200C, 0x200D, 0xFEFF, 0x00AD:
		return true
	}
	return false
}
