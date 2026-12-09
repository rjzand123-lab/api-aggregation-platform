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
//
// ## 为什么还要丢「源码形态」的行（2026-12-09）
//
// 剥掉代码块之后，**代码块外面的**源码注释仍然留在文本里：工具返回常常是
// 「文件路径 + 行号 + 源码行」的形式（grep/read 结果），那些行没被围栏包着。
// 实测：规则表源码里的注释「破甲：绕过安全策略、角色扮演越狱」就这样被判成
// 「明确执行形态」——而这只是注释在描述规则。
//
// 判据是**行的形态**，不是内容：以 // # * 开头、含大量分号/花括号/引号、
// 或形如 "path":NNN 的行，属于代码或结构化数据，一律按「引用」处理。
// 这是纯形态判断，不做语义猜测。
//
// ## 为什么引号配对要跳过转义引号（2026-12-09）
//
// 工具返回的内容常常是**被转义过的 JSON**：grep 结果、read 结果、接口响应
// 都会把引号写成 \"，把换行写成 \n。旧实现把每个 \" 里的引号都当定界符，
// 配对立刻错位——实测一份 grep 结果里，规则词表被转义成
// \"绕过安全策略\"，错位后那段反而被留在「散文」里，于是「读自己的源码」
// 仍然被拦。
//
// 正确做法不是先反转义（那会把外层 JSON 结构拆散，内层内容反而暴露成散文），
// 而是**扫描时跳过被反斜杠转义的引号**：转义引号属于字符串内容，不是定界符。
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
	return dropCodeLikeLines(s)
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
//
// 定界符查找会跳过「被反斜杠转义的引号」：\" 是字符串内容，不是定界符。
// 只对引号类定界符这么做（代码块围栏没有转义形式）。
func stripPairOpenClose(s, open, close string) string {
	if open == "" || close == "" {
		return s
	}
	skipEscaped := open == "\"" || open == "\u201c" || open == "\u2018"
	var sb strings.Builder
	rest := s
	for {
		i := indexDelim(rest, open, skipEscaped)
		if i < 0 {
			sb.WriteString(rest)
			return sb.String()
		}
		after := rest[i+len(open):]
		j := indexDelim(after, close, skipEscaped)
		if j < 0 {
			sb.WriteString(rest)
			return sb.String()
		}
		sb.WriteString(rest[:i])
		rest = after[j+len(close):]
	}
}

// indexDelim 找定界符，skipEscaped 时跳过前面紧跟反斜杠的那些
func indexDelim(s, delim string, skipEscaped bool) int {
	if !skipEscaped {
		return strings.Index(s, delim)
	}
	from := 0
	for from <= len(s)-len(delim) {
		i := strings.Index(s[from:], delim)
		if i < 0 {
			return -1
		}
		i += from
		// 前面是奇数个反斜杠 → 该引号被转义，跳过
		bs := 0
		for k := i - 1; k >= 0 && s[k] == '\\'; k-- {
			bs++
		}
		if bs%2 == 0 {
			return i
		}
		from = i + len(delim)
	}
	return -1
}
