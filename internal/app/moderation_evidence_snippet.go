package app

import "strings"

// ModerationHitSnippets 返回命中词及其前后约 20 个字符的上下文片段。
func ModerationHitSnippets(text string, terms []string, limit int) []string {
	if text == "" || len(terms) == 0 || limit <= 0 {
		return nil
	}
	runes := []rune(text)
	var out []string
	for _, term := range terms {
		if len(out) >= limit {
			break
		}
		if term == "" {
			continue
		}
		termRunes := []rune(term)
		start := -1
		for i := 0; i+len(termRunes) <= len(runes); i++ {
			match := true
			for j := range termRunes {
				if runes[i+j] != termRunes[j] {
					match = false
					break
				}
			}
			if match {
				start = i
				break
			}
		}
		if start < 0 {
			continue
		}
		end := start + len(termRunes)
		lo := start - 20
		if lo < 0 {
			lo = 0
		}
		hi := end + 20
		if hi > len(runes) {
			hi = len(runes)
		}
		var b strings.Builder
		if lo > 0 {
			b.WriteString("…")
		}
		b.WriteString(string(runes[lo:start]))
		b.WriteString("【")
		b.WriteString(string(termRunes))
		b.WriteString("】")
		b.WriteString(string(runes[end:hi]))
		if hi < len(runes) {
			b.WriteString("…")
		}
		out = append(out, b.String())
	}
	if len(out) == 0 {
		return nil
	}
	return out
}
