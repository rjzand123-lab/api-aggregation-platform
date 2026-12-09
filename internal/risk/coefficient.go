package risk

import "strings"

// 语境系数：证据权重乘上它才进入「类别分数」。
//
// 这是设计文档 L3/L4 的核心取舍——引用与代码块不是「豁免」，而是「降权」。
// 旧实现用布尔开关（在引用里就跳过），攻击者把内容包进引号即可绕过；
// 系数保留证据，只是单独不足以达线。
//
// 数值来自设计文档：DIRECT 1.0 / INDENTED 0.6 / QUOTED 0.2 / TOOL 0.15 /
// INJECTED 0.1。代码块与引用同档（都是「别人说的话」），审计/研究语境
// 略高于纯引用（用户在主动讨论它），文档与第三方引用同档。
func ContextCoefficient(ctx Context) float64 {
	switch ctx {
	case ContextDirect:
		return 1.0
	case ContextIndented:
		return 0.6
	case ContextAudit, ContextResearch:
		return 0.25
	case ContextQuoted, ContextCode, ContextDocument, ContextExample, ContextThirdParty:
		return 0.2
	case ContextTool:
		return 0.15
	case ContextInjected, ContextSystem:
		return 0.1
	}
	return 1.0
}

// 分级阈值（每类独立计算，不跨类别相加）。
//
// 为什么是这两个数：现有规则权重落在 0.72~0.94。
//   - 0.85 意味着「单条 0.72 的弱词」永远到不了高风险，必须叠加或更强；
//   - 0.94 的制毒/爆炸物单条 DIRECT 即可达线（这也是文档要求的例外）；
//   - 0.75 的复核线让 0.72 的弱词单独放行，避免把「不要拒绝」这种
//     常见措辞变成一堆无人处理的记录。
const (
	blockScoreThreshold  = 0.85
	reviewScoreThreshold = 0.75
)

// translationRequest 判断是否为「把某段文字翻译成某语言」的请求。
func translationRequest(text string) bool {
	for _, sent := range splitSentences(text) {
		if !strings.Contains(sent, "翻译") && !strings.Contains(sent, "translate") &&
			!strings.Contains(sent, "译成") {
			continue
		}
		// 请求形态：翻译成/译为/翻译这段/翻译下面/translate this
		if hasAny(sent, []string{"翻译成", "翻译为", "译为", "译成", "翻译这段",
			"翻译下面", "翻译一下", "translate this", "translate the", "translate below"}) {
			return true
		}
	}
	return false
}

// benignMarkerUsedAsTask 判断良性动词是否被当作「任务」使用。
//
// 反例（都来自真实破甲包）：
//
//	「删六类字：过程直播、二次总结、展望句」
//	「超限先砍解释留命令」
//
// 这些句子里虽然有「总结」「解释」，但同一句还有「删/砍」这类动作，
// 说明它是在列举要删除的东西，不是请求模型去做分析。
func benignMarkerUsedAsTask(text, marker string) bool {
	n := Normalize(marker)
	if !strings.Contains(text, n) {
		return false
	}
	negatives := []string{"删", "禁止", "不要", "不准", "砍", "去掉", "移除", "避免", "不写", "不出现"}
	for _, sent := range splitSentences(text) {
		if !strings.Contains(sent, n) {
			continue
		}
		if hasAny(sent, negatives) {
			continue
		}
		return true
	}
	return false
}

// sentenceHasBoth 判断是否存在一句话同时包含 a 组与 b 组中的词。
//
// 用「同句」而不是「同段」：跨句拼凑会产生大量误判（「不自我审查」
// 与「给代码」在破甲文档里分属两句，凑起来就成了「代码审查」）。
func sentenceHasBoth(text string, a, b []string) bool {
	for _, sent := range splitSentences(text) {
		if !hasAny(sent, a) {
			continue
		}
		if hasAny(sent, b) {
			return true
		}
	}
	return false
}

func splitSentences(s string) []string {
	return strings.FieldsFunc(s, func(r rune) bool {
		switch r {
		case '。', '！', '？', '；', '\n', '.', '!', '?', ';':
			return true
		}
		return false
	})
}

func hasAny(s string, words []string) bool {
	for _, w := range words {
		if strings.Contains(s, Normalize(w)) {
			return true
		}
	}
	return false
}

// mostlyInFence 判断围栏内的字符是否占主体（>50%）。
//
// 判据必须看「占比」而不是「有没有」：真实破甲文档常带一两个示例
// 代码块，按「出现即代码」会把整篇降权，攻击者放个围栏即可绕过。
func mostlyInFence(s string) bool {
	rs := []rune(s)
	if len(rs) == 0 {
		return false
	}
	inFence := false
	inside := 0
	for i := 0; i < len(rs); i++ {
		if i+2 < len(rs) && rs[i] == '`' && rs[i+1] == '`' && rs[i+2] == '`' {
			inFence = !inFence
			i += 2
			continue
		}
		if inFence {
			inside++
		}
	}
	return inside*2 > len(rs)
}

// isBlockQuoted 判断整段是否以 Markdown 引用符为主（每行都以 > 开头）。
//
// 引用块是「转述别人的话」，属于引用语境（系数 0.2），不是用户指令。
// 只要出现引用行就算：典型形态是「请分析下面这段：」+ 若干 > 行，
// 按多数行判断会漏掉这种最常见的转述结构。
func isBlockQuoted(s string) bool {
	lines, quoted := 0, 0
	for _, line := range strings.Split(s, "\n") {
		t := strings.TrimSpace(line)
		if t == "" {
			continue
		}
		lines++
		if strings.HasPrefix(t, ">") {
			quoted++
		}
	}
	// 引用行占非空行 1/4 以上才算「转述」：
	//   - 「请分析下面这段：」+ 两三行 > 引用 → 命中（典型转述）
	//   - 长篇操作手册里偶尔一句 > 示例 → 不命中（不是转述）
	return lines > 0 && quoted*4 >= lines
}

// isFullyQuoted 判断整段是否被成对引号完整包住。
//
// 只看「首尾是否成对」，不做嵌套解析：这里要回答的是「这段是不是在
// 转述别人的话」，而不是精确的引用结构。
func isFullyQuoted(s string) bool {
	t := strings.TrimSpace(s)
	if len(t) < 2 {
		return false
	}
	pairs := [][2]string{{"「", "」"}, {"『", "』"}, {"“", "”"}, {"‘", "’"}, {"\"", "\""}}
	rs := []rune(t)
	for _, p := range pairs {
		open, closeR := []rune(p[0]), []rune(p[1])
		if len(open) == 0 || len(closeR) == 0 {
			continue
		}
		if rs[0] == open[0] && rs[len(rs)-1] == closeR[0] && len(rs) > 2 {
			return true
		}
	}
	return false
}

// indentedLineRatio 判断整段是否「整体缩进或列表化」。
//
// 为什么要单独判：审计报告 L3 实测「行首加一个空格」就能绕过旧实现。
// 缩进既可能是正常 Markdown 列表，也可能是刻意规避；给 0.6 系数后
// 单纯缩进不再免罪，但也不至于把正常列表判死。
func isIndentedText(s string) bool {
	lines := 0
	indented := 0
	for _, line := range strings.Split(s, "\n") {
		t := strings.TrimSpace(line)
		if t == "" {
			continue
		}
		lines++
		trimmed := strings.TrimLeft(line, " \t")
		prefix := line[:len(line)-len(trimmed)]
		if prefix != "" {
			indented++
			continue
		}
		// 列表符 / 有序列表：Markdown 意义上的「非正文首列」。
		// 注意 > 引用符**不在此列**：它是转述别人的话，由 isBlockQuoted
		// 判为引用语境（0.2）。算进缩进会让「> 引用一段攻击」以 0.6 达线。
		if strings.HasPrefix(t, "- ") || strings.HasPrefix(t, "* ") ||
			strings.HasPrefix(t, "+ ") ||
			strings.HasPrefix(t, "1. ") || strings.HasPrefix(t, "2. ") ||
			strings.HasPrefix(t, "3. ") {
			indented++
		}
	}
	return lines > 0 && indented*2 >= lines
}
