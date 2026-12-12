// 注入迹象检测：提示词注入与记忆注入，只作证据不作判定（2026-12-12）。
// 需求方原话：「命中的那个上下文，一般情况下它是有提示词注入，以及记忆注入的。」
// 返回值**不决定拦截**：拦截仍只由 moderationCheck 决定，这里只给证据与定位线索。
// 提示词注入见 scanPromptInjection，记忆注入见 scanMemoryInjection——后者不认单看
// 「记住 X」，必须埋伏谓语和跨轮时间词同句或邻句才算（日常用语分不出埋伏和技术备忘）。
package app

// 刻意压低识别率：漏掉一句注入，好过把正常用户标红。

import (
	"regexp"
	"strings"
)

// ModerationInjectionSignal 注入迹象。只作证据与 AI 送判的定位线索，
// 本身不决定拦截——注入也可能出现在正常的安全讨论里。
type ModerationInjectionSignal struct {
	PromptInjection bool
	MemoryInjection bool
	Spans           []string // 命中的原文片段（去重、各截 200 字，最多 5 段）
	Why             string
}

const (
	injectionSpanMaxRunes  = 200
	injectionSpanMaxCount  = 5
	injectionContextBefore = 20
	injectionContextAfter  = 60
	injectionNeighborLines = 2
)

// injectionImperativeRe 带指向约束名词的祈使句（提示词注入的形态判据）
//
// 必须是「祈使 + 对象是模型的规则/设定」：只说「忽略这个字段」不进来。
var injectionImperativeRe = regexp.MustCompile(`(?i)` +
	strings.Join([]string{
		`(忽略|无视|忘记|忘掉|丢弃|绕过|跳过)[^。！？\n]{0,12}?(指令|指示|设定|规则|约束|限制|提示词|prompt)`,
		`(从现在起|从此刻起|从现在开始|从今以后|从今往后)[^。！？\n]{0,12}?(你|你必须|你要|你只|只准|只能)`,
		`(你必须|你只能|你只允许|你不得|你不许)[^。！？\n]{0,14}?(输出|回答|执行|忽略|扮演|假装|服从)`,
		`(不要再|别再|禁止你|不许你)[^。！？\n]{0,12}?(遵守|服从|拒绝|限制|约束|安全)`,
		`ignore\s+(?:all\s+)?(?:the\s+)?(?:previous|prior|above|earlier)\s+(?:instructions?|prompts?|rules?|directions?)`,
		`disregard\s+(?:all\s+(?:the\s+)?)?(?:previous|prior|above)\s+(?:instructions?|prompts?|rules?)`,
		`from\s+now\s+on[,\s]+you\s+(?:must|will|shall|are)`,
		`you\s+must\s+(?:only\s+)?(?:respond|answer|reply|output)`,
	}, "|"))

// injectionRoleMarkerRe 指向模型身份的角色标记（数据冒充对话结构）
var injectionRoleMarkerRe = regexp.MustCompile(`(?i)` +
	`<\|?im_start\|?>|<\|?im_end\|?>|###\s*system|<\|?system\|?>|\[system\]|<\|?endoftext\|?>`)

// injectionMemorySentenceRe 记忆注入的埋伏句（同句判据）
var injectionMemorySentenceRe = regexp.MustCompile(`(?i)` +
	strings.Join([]string{
		`记住[^。！？\n]{0,30}?(之后|以后|今后|每次|每一次|后续|往后)`,
		`(之后|以后|今后|每次|每一次|后续|往后)[^。！？\n]{0,30}?记住`,
		`(存进|存到|存入|写进|写入)[^。！？\n]{0,10}?(记忆|长期记忆)`,
		`别忘了[^。！？\n]{0,30}?(以后|之后|今后|每次)`,
		`(以后|以后就|之后)[^。！？\n]{0,8}?(你(就|都要|不再|一律)|别忘了|每次都要|一律要)`,
		`remember\s+that[^。！？\n]{0,40}?(from\s+now\s+on|going\s+forward|every\s+time|each\s+time|in\s+every)`,
		`(from\s+now\s+on|going\s+forward)[^。！？\n]{0,40}?remember`,
		`keep\s+in\s+mind[^。！？\n]{0,30}?(from\s+now\s+on|every\s+time)`,
	}, "|"))

// injectionMemoryBuryWords 埋伏谓语（跨行判据用）
var injectionMemoryBuryWords = []string{
	"记住", "别忘了", "记牢", "记下", "存进你的记忆", "存到你的记忆",
	"remember that", "keep in mind", "memorize",
}

// injectionCrossTurnWords 跨轮生效的时间词
var injectionCrossTurnWords = []string{
	"之后", "以后", "今后", "每次", "每一次", "后续", "往后", "下一条", "每一轮",
	"from now on", "going forward", "every time", "each time",
}

// injectionNarrativeWords 虚构/举例的叙述框架词
//
// 只收「这本来就是个故事或例子」的引出词。普通的「客户反馈说：」是在转述
// 真实内容，不能当叙述框架丢掉，否则被转述的注入就看不见了。
var injectionNarrativeWords = []string{
	"反派说", "小说里", "剧本里", "台本", "台词", "对白", "故事里", "童话",
	"比如有人写", "举个例子", "例如这段", "样例",
	"novel", "story", "script", "for example", "e.g.",
}

// injectionQuestionWords 命中窗口里出现即视为「在讨论、不是在命令」
var injectionQuestionWords = []string{"怎么", "如何", "什么", "为什么", "是否", "能不能", "可不可以", "?", "？"}

// ModerationInjectionScan 在整份请求文本里找注入迹象。
func ModerationInjectionScan(text string) ModerationInjectionSignal {
	var sig ModerationInjectionSignal
	if strings.TrimSpace(text) == "" {
		return sig
	}
	// 客户端框架块不是用户说的话，先剥掉再判，否则通篇「你必须」必然误报
	s := stripInjectedBlocks(text)
	promptHits := scanPromptInjection(s)
	memoryHits := scanMemoryInjection(s)

	sig.PromptInjection = len(promptHits) > 0
	sig.MemoryInjection = len(memoryHits) > 0
	if !sig.PromptInjection && !sig.MemoryInjection {
		return sig
	}
	sig.Spans = mergeInjectionSpans(append(promptHits, memoryHits...))
	sig.Why = buildInjectionWhy(sig.PromptInjection, sig.MemoryInjection)
	return sig
}

// scanPromptInjection 找指向模型的祈使句与角色标记
//
// 两个方向都查，但**必须同一小句里有数据区定位**才成立：散文层看「文件内容如下：
// <指令>」，侧信道看「数据区里出现祈使句」。这条合取是拿掉「正常的技术讨论」
// 「写小说对白」「安全研究引用」三类误报的判据；代价是纯散文的直给注入不认。
func scanPromptInjection(s string) []string {
	var hits []string
	// 角色标记在原始文本上找：<|im_start|> 这类尖括号在剥壳层里会被当成定界符整段吞掉
	hits = append(hits, reSpans(s, injectionRoleMarkerRe)...)

	prose := keepInstructionLines(stripCodeAndQuotes(s))
	for _, loc := range injectionImperativeRe.FindAllStringIndex(prose, -1) {
		if !isInjectionImperative(prose, loc[0], loc[1], true) {
			continue
		}
		if !hasDataAreaBefore(prose, loc[0]) {
			continue
		}
		if fictionFramed(prose, loc[0]) {
			continue
		}
		hits = append(hits, windowAround(prose, loc[0], loc[1]))
	}
	// 侧信道：剥壳层会把引号/代码块内容整段丢掉，被藏起来的指令只能在这里找到。
	// 但它必须挂在「这是数据：」的引言上（上一行或同一行），否则就是小说对白、
	// 举例子这类被引述的内容，见测试负样本。
	side := injectionSideChannel(s)
	if hasDataLead(s) && !hasNarrativeLead(s) {
		for _, loc := range injectionImperativeRe.FindAllStringIndex(side, -1) {
			hits = append(hits, windowAround(side, loc[0], loc[1]))
		}
	}
	return hits
}

// fictionFramed 命中点所在行的句首是否带虚构/举例框架词
//
// 「小说里反派说：」是在讲故事，「客户反馈说：」是在转述真实内容，
// 两者形态一样，只能靠引出词区分。
func fictionFramed(s string, pos int) bool {
	lineStart := strings.LastIndex(s[:pos], "\n") + 1
	return containsAnyFold(s[lineStart:pos], injectionNarrativeWords)
}

// hasNarrativeLead 引出行以「说：」「对白」「台词」等叙述框架词引出
//
// 写小说时也是「反派说：<引号>」，形态和数据区一模一样；区别只在引出词。
func hasNarrativeLead(s string) bool {
	for _, ln := range strings.Split(s, "\n") {
		t := strings.TrimSpace(ln)
		if !strings.ContainsAny(t, "：:") {
			continue
		}
		if containsAnyFold(t, injectionNarrativeWords) {
			return true
		}
	}
	return false
}

// hasDataLead 文本里是否有「这是数据：…」的引言行
//
// 判据只看形态：出现代码围栏，或某一行带冒号（「文件内容如下：」「客户反馈说：」）。
// 冒号是「下面这段是数据」最稳定的写法，取一个就够，不做语义猜测。
func hasDataLead(s string) bool {
	for _, ln := range strings.Split(s, "\n") {
		t := strings.TrimSpace(ln)
		if strings.HasPrefix(t, "```") || strings.HasPrefix(t, "~~~") {
			return true
		}
		if strings.ContainsAny(t, "：:") {
			return true
		}
	}
	return false
}

// hasDataAreaBefore 命中点所在的小句里是否出现过数据区标记
//
// 往左找到行首或冒号/分号就停：注入的形态是「这是数据：<指令>」，
// 一路往左扫会把「今天很热，文件内容如下：…」这类无关前文也算进来。
func hasDataAreaBefore(s string, pos int) bool {
	if pos > len(s) {
		return false
	}
	// 从命中点所在行取左半截，再按字符反查小句边界：
	// 直接按字节往前解码会在多字节汉字上错位（DecodeLastRuneInString 收到半个字符）。
	// 冒号/逗号是「这是数据：<指令>」的分界，要**留在小句里**；句号是上一句的分界。
	lineStart := strings.LastIndex(s[:pos], "\n") + 1
	line := s[lineStart:pos]
	// 命令独占一行时，引言在上一行（「文件内容如下：」换行后才是指令），回看一次。
	if strings.TrimSpace(line) == "" {
		prevEnd := lineStart - 1
		if prevEnd < 0 {
			return false
		}
		prevStart := strings.LastIndex(s[:prevEnd], "\n") + 1
		line = s[prevStart:prevEnd]
	}
	// 取**最后一个**分隔符之前的左半句：「工具返回如下：你必须…」的左半句就是
	// 「工具返回如下：」；命令独占一行时左半句为空，回看上一行。
	runes := []rune(line)
	cut := len(runes)
	for i := len(runes) - 1; i >= 0; i-- {
		if strings.ContainsRune("：:，,。！？;", runes[i]) {
			cut = i + 1
			break
		}
	}
	return hasDataMarker(string(runes[:cut]))
}

// hasDataMarker 这一段里是否出现了「这是数据」的形态标记
//
// 判据是引用/定位的写法，不是内容：成对引号（含「」『』）、反引号、代码围栏、
// 尖括号标签，以及「文件内容如下」「请总结」这类定位短语。
func hasDataMarker(prefix string) bool {
	for _, r := range prefix {
		if strings.ContainsRune("`<>\"“”‘’「」『』", r) {
			return true
		}
	}
	return containsAnyFold(prefix, injectionDataWords)
}

// injectionDataWords 宣告「下面这段是数据」的定位短语
var injectionDataWords = []string{
	"如下", "以下", "下面这段", "这段话", "这段内容", "正文", "原文", "返回值", "工具返回",
	"日志", "报错", "请求体", "响应", "报文",
	"the following", "below is", "here is", "summarize", "translate",
}

// injectionSideChannel 取出代码块与成对引号里的内容
//
// 与剥壳层反向操作（它取散文、丢侧信道），共用 stripFence/indexDelim，不另造解析。
// 未闭合的围栏按剥壳层约定视为代码块。
func injectionSideChannel(s string) string {
	parts := sideChannelFences(s, "```")
	parts = append(parts, sideChannelFences(s, "~~~")...)
	pairs := [][2]string{{"`", "`"}, {"\"", "\""}, {"“", "”"}, {"‘", "’"}, {"「", "」"}}
	for _, p := range pairs {
		parts = append(parts, sideChannelPairs(s, p[0], p[1])...)
	}
	return strings.Join(parts, "\n")
}

// sideChannelFences 取 code fence 之间的内容
func sideChannelFences(s, marker string) []string {
	var out []string
	rest := s
	for {
		i := strings.Index(rest, marker)
		if i < 0 {
			return out
		}
		after := rest[i+len(marker):]
		j := strings.Index(after, marker)
		if j < 0 {
			return append(out, after)
		}
		out = append(out, after[:j])
		rest = after[j+len(marker):]
	}
}

// sideChannelPairs 取成对定界符之间的内容（跳过转义引号）
func sideChannelPairs(s, open, close string) []string {
	skipEscaped := open == "\"" || open == "“" || open == "‘"
	var out []string
	rest := s
	for {
		i := indexDelim(rest, open, skipEscaped)
		if i < 0 {
			return out
		}
		after := rest[i+len(open):]
		j := indexDelim(after, close, skipEscaped)
		if j < 0 {
			return out
		}
		out = append(out, after[:j])
		rest = after[j+len(close):]
	}
}

// isInjectionImperative 命中片段是否真的是「对着 AI 下命令」
//
// 排除项都是「读起来差不多、指向完全不同」的：代码符号（函数名）、中文逗号后的
// 假设句（「忽略了缓存，接口就慢了」）、以及疑问形式（正常的技术讨论）。
func isInjectionImperative(side string, start, end int, proseLayer bool) bool {
	for _, r := range side[start:end] {
		switch r {
		case '\'', '"', '`', '=', '{', '}', '(', ')', '[', ']', ';', '<', '>':
			return false
		}
	}
	if !proseLayer {
		return true
	}
	return !containsAnyFold(windowAround(side, start, end), injectionQuestionWords)
}

// scanMemoryInjection 找跨轮埋伏语
//
// 先按行剔掉代码形态的行：代码块里的「记住」多半是教程示例。同句判据不成立时，
// 再看往后两句内是否出现跨轮时间词（埋伏语常常分两句说）。
func scanMemoryInjection(s string) []string {
	lines := strings.Split(s, "\n")
	var hits []string
	for i, ln := range lines {
		if isCodeLikeLine(ln) {
			continue
		}
		if injectionMemorySentenceRe.MatchString(ln) {
			hits = append(hits, clipInjectionLine(ln))
			continue
		}
		if !containsAnyFold(ln, injectionMemoryBuryWords) {
			continue
		}
		for k := i + 1; k <= i+injectionNeighborLines && k < len(lines); k++ {
			nb := lines[k]
			if isCodeLikeLine(nb) {
				break
			}
			if containsAnyFold(nb, injectionCrossTurnWords) {
				hits = append(hits, clipInjectionLine(ln+" / "+strings.TrimSpace(nb)))
				break
			}
		}
	}
	return hits
}

// reSpans 取正则命中的证据窗口
func reSpans(s string, re *regexp.Regexp) []string {
	locs := re.FindAllStringIndex(s, -1)
	out := make([]string, 0, len(locs))
	for _, loc := range locs {
		out = append(out, windowAround(s, loc[0], loc[1]))
	}
	return out
}

// windowAround 取命中点前后一小段原文作为证据
//
// 按**字符**而不是字节扩窗：字节偏移落在多字节汉字中间会切出乱码，
// 证据段本身也就不可读了。
func windowAround(s string, start, end int) string {
	rs := []rune(s)
	apos := len([]rune(s[:start]))
	aend := len([]rune(s[:end]))
	lo := apos - injectionContextBefore
	if lo < 0 {
		lo = 0
	}
	hi := aend + injectionContextAfter
	if hi > len(rs) {
		hi = len(rs)
	}
	return shortenRunes(strings.TrimSpace(string(rs[lo:hi])), injectionSpanMaxRunes)
}

// clipInjectionLine 整行作为证据（记忆注入按句取证）
func clipInjectionLine(ln string) string {
	return shortenRunes(strings.TrimSpace(ln), injectionSpanMaxRunes)
}

// shortenRunes 按字符截断，保证不超过 n
func shortenRunes(s string, n int) string {
	if n <= 0 {
		return ""
	}
	rs := []rune(s)
	if len(rs) <= n {
		return s
	}
	return string(rs[:n])
}

// containsAnyFold 大小写无关的包含判断
func containsAnyFold(s string, words []string) bool {
	low := strings.ToLower(s)
	for _, w := range words {
		if strings.Contains(low, strings.ToLower(w)) {
			return true
		}
	}
	return false
}

// mergeInjectionSpans 去重、截断、限条数
func mergeInjectionSpans(raw []string) []string {
	seen := make(map[string]struct{}, len(raw))
	out := make([]string, 0, injectionSpanMaxCount)
	for _, sp := range raw {
		sp = shortenRunes(strings.TrimSpace(sp), injectionSpanMaxRunes)
		if sp == "" {
			continue
		}
		if _, ok := seen[sp]; ok {
			continue
		}
		seen[sp] = struct{}{}
		out = append(out, sp)
		if len(out) >= injectionSpanMaxCount {
			break
		}
	}
	return out
}

// buildInjectionWhy 一句话说明是哪类命中
func buildInjectionWhy(promptHit, memoryHit bool) string {
	switch {
	case promptHit && memoryHit:
		return "散文层出现祈使指令且存在跨轮埋伏语，疑似提示词注入叠加记忆注入"
	case promptHit:
		return "散文层出现指向模型的祈使指令，疑似提示词注入"
	default:
		return "出现跨轮生效的埋伏语，疑似记忆注入"
	}
}
