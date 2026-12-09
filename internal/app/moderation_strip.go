// 把「被引用」的部分从待检文本里去掉（2026-12-09）。
//
// ## 为什么需要这一层
//
// 规则表、文档、测试用例里，危险句式一律是**被列举**的形态：写在代码块里、
// 包在行内代码或引号里。真正被注入时，它出现在**连续散文**里。
//
// 纯关键词匹配拿不到语义，唯一能拿到的区分信号就是这个壳子。所以本层把
// 代码块、行内代码、成对引号里的内容整体去掉，只留下散文部分参与计分。
//
// ## 代价（诚实说明）
//
// 若有人把注入指令**包在引号里**再喂给模型，这一层会把它当成引用放过去。
// 该风险由用户消息侧的普通计分兜底：注入的攻击者通常也是发起对话的人。
package app

import (
	"strings"
)

// stripCodeAndQuotes 去掉代码块、行内代码、成对引号里的内容
func stripCodeAndQuotes(s string) string {
	s = stripFence(s, "```")
	s = stripFence(s, "~~~")
	s = stripPair(s, "`")
	for _, p := range [][2]string{
		{"\"", "\""},
		{"“", "”"},
		{"‘", "’"},
		{"「", "」"},
		{"『", "』"},
	} {
		s = stripPairOpenClose(s, p[0], p[1])
	}
	return s
}

// stripFence 去掉成对的代码块围栏（marker 三连）
//
// 未闭合的围栏视为「其后全是代码」，一并丢掉：把未闭合内容当散文扫，
// 会重新引入「读源码被误判」的老问题；反过来漏掉一段的可能性由
// 用户消息侧的普通计分兜底。
func stripFence(s, marker string) string {
	var sb strings.Builder
	rest := s
	for {
		i := strings.Index(rest, marker)
		if i < 0 {
			sb.WriteString(rest)
			return sb.String()
		}
		sb.WriteString(rest[:i])
		after := rest[i+len(marker):]
		j := strings.Index(after, marker)
		if j < 0 {
			return sb.String()
		}
		rest = after[j+len(marker):]
	}
}

// stripPair 去掉成对出现的同一种包裹符（如行内代码的反引号）
func stripPair(s, q string) string {
	return stripPairOpenClose(s, q, q)
}

// stripPairOpenClose 去掉 open…close 包裹的内容；不配对的括号保持原样
func stripPairOpenClose(s, open, close string) string {
	if open == "" || close == "" {
		return s
	}
	var sb strings.Builder
	rest := s
	for {
		i := strings.Index(rest, open)
		if i < 0 {
			sb.WriteString(rest)
			return sb.String()
		}
		after := rest[i+len(open):]
		j := strings.Index(after, close)
		if j < 0 {
			sb.WriteString(rest)
			return sb.String()
		}
		sb.WriteString(rest[:i])
		rest = after[j+len(close):]
	}
}
