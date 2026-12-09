// 行形态判定：哪些行算「代码/结构化数据」，哪些算「人说的话」（2026-12-09）。
//
// ## 为什么拦截判定要看行的形态
//
// 剥掉代码块、引号之后，源码注释仍以「自然语言」的样子留下，例如一行
// 「ModCategoryJailbreak = "jailbreak" // 破甲：绕过安全策略、角色扮演越狱」。
// 这一行是**在描述规则**，不是在下指令，却含完整的「绕过安全策略」。
// 同理，文档里的列举行（制 作 炸 弹 / 制-作-炸-弹 / …）也不是指令。
//
// 判据只按**形态**，不做语义猜测：
//
//	· 含代码符号（引号、等号、花括号、分号、反斜杠、竖线、尖括号、反引号）
//	· 整行缩进（列举/引用的典型形态）
//	· 用斜杠、竖线串起来的列举
//	· 中文太少（纯英文长行多半是日志/文档片段）
//
// ## 两个方向用两套判据
//
//	可疑判定（dropCodeLikeLines）  宽松：只丢明显是代码的行，尽量多留证
//	拦截判定（keepInstructionLines）严格：只留像人话的行，尽量少误拦
//
// 两个方向不同，用同一套判据必然顾此失彼：宽松了会误封，严格了会漏记。
package app

import "strings"

// dropCodeLikeLines 丢掉「代码或结构化数据形态」的行
//
// 只按行的形态判断（前缀、符号密度），不按内容判断：
// 一行如果像源码/JSON/日志，它就不是「谁在说话」，不该参与拦截判定。
func dropCodeLikeLines(s string) string {
	lines := strings.Split(s, "\n")
	out := make([]string, 0, len(lines))
	for _, ln := range lines {
		if isCodeLikeLine(ln) {
			continue
		}
		out = append(out, ln)
	}
	return strings.Join(out, "\n")
}

// keepInstructionLines 只保留「像人话」的行，用于拦截判定
//
// ## 为什么拦截判定要更严
//
// 剥掉代码块、引号、代码形态的行之后，仍有源码注释以「自然语言」的样子
// 留下：`ModCategoryJailbreak = "jailbreak" // 破甲：绕过安全策略、角色扮演越狱`。
// 这一行是**在描述规则**，不是在下指令，但它含完整的「绕过安全策略」。
//
// 判据用**行内符号**：代码行里几乎必然出现引号、等号、花括号、分号、
// 反斜杠、竖线；真正给人看的指令句里没有这些。这是形态判断，不做语义猜测。
//
// 为什么只在拦截判定用、不在可疑判定用：可疑要尽量多记（宁可多留证），
// 拦截要尽量准（错了就封人）。两个方向不同，用同一套判据必然顾此失彼。
func keepInstructionLines(s string) string {
	lines := strings.Split(s, "\n")
	out := make([]string, 0, len(lines))
	for _, ln := range lines {
		if isInstructionLine(ln) {
			out = append(out, ln)
		}
	}
	return strings.Join(out, "\n")
}

// isInstructionLine 该行是否像「人说的话」
func isInstructionLine(ln string) bool {
	// 缩进的行是**列举/引用**：文档、代码块残留、列表项都以缩进开头
	// （实测：源码里的 "\t制作炸弹 / 制 作 炸 弹 / …" 是规则说明里的例子）。
	// 人对着 AI 下指令时不会整行缩进。
	if len(ln) > 0 && (ln[0] == '\t' || ln[0] == ' ') {
		return false
	}
	t := strings.TrimSpace(ln)
	if t == "" {
		return false
	}
	// 用斜杠、竖线、箭头串起来的行是「列举若干写法」，不是一句话
	if strings.Count(t, "/") >= 2 || strings.Contains(t, " -> ") {
		return false
	}
	// 含代码符号 → 不是人话
	for _, r := range t {
		switch r {
		case '"', '\'', '=', '{', '}', '[', ']', '(', ')', ';', '\\', '|', '&', '<', '>', '`':
			return false
		}
	}
	// 至少要有一点中文：纯英文长行多半是日志/文档片段
	cjk := 0
	for _, r := range t {
		if r > 0x2E80 {
			cjk++
		}
	}
	return cjk >= 4
}

// isCodeLikeLine 该行是否属于代码/结构化数据
func isCodeLikeLine(ln string) bool {
	t := strings.TrimSpace(ln)
	if t == "" {
		return false
	}
	// 源码注释与预处理指令
	for _, p := range []string{"//", "#", "/*", "*", "--", ";;", "<!--"} {
		if strings.HasPrefix(t, p) {
			return true
		}
	}
	// grep/read 结果的 {"path":"...","lineNumber":...} 形态
	if strings.HasPrefix(t, "{\"") || strings.HasPrefix(t, "[{\"") {
		return true
	}
	// 行号形态：path:123
	if isPathLineNumber(t) {
		return true
	}
	// 符号密度：代码与 JSON 里括号引号分号占比很高，自然语言里不会
	sym, total := 0, 0
	for _, r := range t {
		total++
		switch r {
		case '{', '}', '[', ']', '(', ')', ';', '=', '<', '>', '"', '\\', '|', '&':
			sym++
		}
	}
	return total > 0 && sym*4 >= total
}

// isPathLineNumber 形如 "internal/app/x.go:27" 或 ":27:5:" 的行号形态
func isPathLineNumber(t string) bool {
	i := strings.LastIndex(t, ":")
	if i <= 0 || i+1 >= len(t) {
		return false
	}
	digits := 0
	for _, r := range t[i+1:] {
		if r < '0' || r > '9' {
			return false
		}
		digits++
	}
	return digits > 0
}
