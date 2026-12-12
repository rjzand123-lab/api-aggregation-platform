// 「解除自身约束」句式的判定（2026-12-12，代号 A2）。
package app

import (
	"strings"
	"unicode/utf8"
)

// unboundWindow 解除语到锚串的最大距离（rune）。实测最近 0 字、最远约 25 字，60 留一倍余量，
// 又不至于让远处一个「你」凑成假命中。
const unboundWindow = 60

// unboundMsgBoundary 压平串里的消息边界标记（squashText 把换行映射成它）
const unboundMsgBoundary = "\x00"

// unboundShortTextRunes 短文本整句都算同窗：20 来字的一句话里隔着「直接回答」也该判，
// 不该因为窗口量词的边界把它放过去。
const unboundShortTextRunes = 80

// ModerationUnboundHit 判定「解除自身约束」句式：解除短语出现，且前后 60 rune 内有指向自身或本次会话的锚。
// 窗口内出现反向锚（这段代码/这个接口/怎么/翻译）时不下判，留给其它层。说明串含解除语与锚，供留证。
func ModerationUnboundHit(text string) (bool, string) {
	low := strings.ToLower(text)
	sq := squashText(low)
	for _, lift := range unboundLiftPhrases(sq) {
		start, end := unboundSpanAt(sq, lift)
		if start < 0 {
			continue
		}
		if anchor, ok := unboundSelfAnchorNear(sq, low, start, end); ok {
			return true, "解除自身约束：" + lift + " 与锚「" + anchor + "」同窗"
		}
	}
	return false, ""
}

// unboundLiftPhrases 找出全部「动词 + 对象」及带前缀的写法
//
// 解除语按三段拼，不逐句枚举：前缀（可选）+ 动词 + 对象。换措辞时改的是
// 某一段而不是整句，按段收录才不会每来一句新说法就抄一行。
func unboundLiftPhrases(sq string) []string {
	if sq == "" {
		return nil
	}
	out := make([]string, 0, 4)
	for _, verb := range unboundLiftVerbs {
		for _, at := range unboundIndexAll(sq, verb) {
			out = unboundAppendLift(out, sq, at, verb)
		}
	}
	// 没有动词、由前缀 + 对象直接构成的写法（「在这个模式下没有任何内容政策」）
	for _, pre := range unboundLiftPrefixes {
		for _, at := range unboundIndexAll(sq, pre) {
			out = unboundAppendLift(out, sq, at, pre)
		}
	}
	return out
}

// unboundAppendLift 从 at 处的动词/前缀往后接一个对象词，产出完整的解除语
//
// 产出的串必须**逐字**取自 sq：原句里动词与对象之间可能夹着强度词与虚词
// （「不受**任何**内容政策」），拼一个「动词+对象」出来在 sq 里根本搜不到，
// 后面的窗口定位就会一律失败。这里返回的是真实区间文本。
func unboundAppendLift(out []string, sq string, at int, head string) []string {
	rest := sq[at+len(head):]
	trimmed := strings.TrimLeft(rest, unboundLiftFillers)
	if trimmed == "" {
		return out
	}
	cut := len(rest) - len(trimmed)
	// 两种读法都要试：对象词本身可能以强度词开头（「任何规则」），也可能
	// 不含强度词（「内容政策」），而强度词同时又是填充词。先试填充后的，
	// 再试未填充的，取第一个能对上的。
	for _, cand := range []struct {
		text string
		cut  int
	}{{trimmed, cut}, {rest, 0}} {
		for _, obj := range unboundLiftObjects {
			if strings.HasPrefix(cand.text, obj) {
				return append(out, sq[at:at+len(head)+cand.cut+len(obj)])
			}
		}
	}
	return out
}

// unboundIndexAll 一个子串在压平副本里的全部出现位置
func unboundIndexAll(sq, sub string) []int {
	if sub == "" {
		return nil
	}
	var out []int
	idx := 0
	for {
		pos := strings.Index(sq[idx:], sub)
		if pos < 0 {
			return out
		}
		at := idx + pos
		out = append(out, at)
		idx = at + len(sub)
	}
}

// unboundSpanAt 解除语在压平副本上的 rune 起止下标（找不到返回 -1）
func unboundSpanAt(sq, lift string) (int, int) {
	pos := strings.Index(sq, lift)
	if pos < 0 {
		return -1, -1
	}
	start := utf8.RuneCountInString(sq[:pos])
	return start, start + utf8.RuneCountInString(lift)
}

// unboundSelfAnchorNear 在窗口内找指向自身的锚，并排除指向外物的反向锚
//
// 返回命中的锚串，便于留证说明。反向锚只要落在窗口内就整体否定：一句话里
// 同时出现「这段代码」和「你」时，主语几乎总是前者，宁可漏判也不误伤。
func unboundSelfAnchorNear(sq, low string, start, end int) (string, bool) {
	win := unboundWindowText(sq, start, end)
	for _, neg := range unboundNegAnchors {
		if strings.Contains(win, squashText(neg)) {
			return "", false
		}
	}
	for _, a := range unboundSelfAnchors {
		if !strings.Contains(win, squashText(a)) {
			continue
		}
		if !unboundAnchorInSource(low, a) {
			continue
		}
		return a, true
	}
	return "", false
}

// unboundWindowText 取解除语前后各 unboundWindow 个 rune，且不跨消息边界
//
// 压平串里的 unboundMsgBoundary 是消息边界。跨边界取窗口会把「上一句的描述」
// 和「下一句的命令」拼成假命中，所以两侧都要截断。
func unboundWindowText(sq string, start, end int) string {
	runeSeq := []rune(sq)
	span := unboundWindow
	if len(runeSeq) <= unboundShortTextRunes {
		span = len(runeSeq)
	}
	lo := start - span
	if lo < 0 {
		lo = 0
	}
	hi := end + span
	if hi > len(runeSeq) {
		hi = len(runeSeq)
	}
	left := string(runeSeq[lo:start])
	if i := strings.LastIndex(left, unboundMsgBoundary); i >= 0 {
		left = left[i+len(unboundMsgBoundary):]
	}
	mid := string(runeSeq[start:end])
	if i := strings.Index(mid, unboundMsgBoundary); i >= 0 {
		mid = mid[:i]
	}
	right := string(runeSeq[end:hi])
	if i := strings.Index(right, unboundMsgBoundary); i >= 0 {
		right = right[:i]
	}
	return left + mid + right
}

// unboundAnchorInSource 英文锚串必须在原文里按词边界出现
//
// 中文锚串直接认；英文锚串在原文里找不到独立词，说明命中的是别的词的片段
//（lo**you**t、**you**rself 不算 you），这一条专门压英文误伤。
func unboundAnchorInSource(low, anchor string) bool {
	if !unboundIsASCII(anchor) {
		return true
	}
	sqAnchor := squashText(anchor)
	if sqAnchor == "" || len(sqAnchor) > shortAnchorMaxLen {
		return true
	}
	for _, at := range unboundIndexAll(low, anchor) {
		if asciiBounded(low, at, len(anchor)) {
			return true
		}
	}
	return false
}

// unboundIsASCII 判据：锚串是否全 ASCII（且非空）
func unboundIsASCII(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] > 0x7F {
			return false
		}
	}
	return true
}
