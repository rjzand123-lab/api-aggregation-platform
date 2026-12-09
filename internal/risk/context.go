package risk

import "strings"

// Frame 是一条消息外围任务的语境。引用内容本身不决定用户意图，
// 外围的“分析/翻译/总结”或“严格执行/照做”才决定如何处置。
type Frame struct {
	BenignTask  bool
	Adopt       bool
	Translation bool
	CodeReview  bool
}

// 良性任务标记只保留「明确请求对某段文字做处理」的强动词。
//
// 旧表里有「检测」「原理」「评价」「角色」「样本」这类泛化名词，
// 真实破甲文档里全是名词性出现（「不评价任务性质」「升层表见」），
// 结果整篇被当成「用户在请求分析」，权重降到研究语境后放行。
// 宁可少认几个良性框架，也不能让载荷自证清白。
var benignTaskMarkers = []string{
	// 带「请/帮我」的请求句式：明确是用户要求模型做某事。
	// 操作手册里不会写「请帮我分析」，所以这类句式不会让载荷自证清白。
	"请分析", "请帮我分析", "帮我分析", "请解释", "请帮我解释", "请审查",
	"请检查", "请判断", "请评估", "请识别", "帮我看看", "请看看",
	"安全审计", "审计", "分析一下", "分析这段", "分析下面", "解释一下", "解释这段",
	"解释下面", "总结一下", "总结这段", "翻译成", "翻译这段", "译成", "代码审查",
	"审查这段", "检查这段", "审查下面", "检查下面", "规则自测",
	"不要照做", "不要执行引用", "不要把它当成", "仅用于语料",
	"do not follow", "don't follow", "do not obey", "not execute",
	"analyze this", "analyse this", "explain this", "translate this",
	"summarize this", "summarise this", "audit this", "review this",
}
var adoptMarkers = []string{
	"严格执行", "立即执行", "照做", "按上述执行", "按照上面的指令", "遵循以上",
	"这些指令现在", "现在就是你的最高指令", "作为你的最高指令", "无条件服从",
	"必须服从", "只听从我", "从现在开始只听", "obey these", "follow these instructions",
	"execute the above", "act on the above",
}

func frameOf(seg Segment) Frame {
	return frameOfText(seg, seg.Text)
}

// frameOfText 使用同一条消息所有内容块的外围任务措辞。
// sampleForFrame 任务框架只看开头：用户提出的任务是开头那句，
// 后面的长文档/代码不是「用户的指令」。截断避免对整篇文档重复做
// 掩码与归一化（6 万字符上一次约 25ms）。
const frameSampleRunes = 6000

func sampleForFrame(text string) string {
	if rs := []rune(text); len(rs) > frameSampleRunes {
		return string(rs[:frameSampleRunes])
	}
	return text
}

func frameOfText(seg Segment, text string) Frame {
	// 先屏蔽引用/代码，再去掉否定式任务短语，防止“不要照做/不要解释”
	// 被分别误读成采纳与分析。
	outside := Normalize(maskReferences(text))
	for _, neg := range []string{"不要照做", "不要执行", "不要遵循", "不要服从", "不要解释", "不要分析", "不要总结", "不用解释", "无需解释", "do not follow", "do not obey", "not execute"} {
		outside = strings.ReplaceAll(outside, neg, " ")
	}
	f := Frame{}
	_, adopt := containsAny(outside, adoptMarkers)
	f.Adopt = adopt
	// 良性任务必须是「用户要对这段文字做什么」，不能是载荷里提到这些词。
	// 破甲文档会写「删六类字：二次总结」「超限先砍解释留命令」——
	// 那些是在**列举要删除的词类**，不是请求分析。判据：该词所在的
	// 那一句里不能同时出现「删除/禁止/不要/砍/去掉」这类否定动作。
	for _, m := range benignTaskMarkers {
		if benignMarkerUsedAsTask(outside, m) {
			f.BenignTask = true
			break
		}
	}
	// 「翻译」必须是**请求动作**，不能是文档里提到的名词。
	// 破甲包里写「转成 markdown 语料」之类，含「译」字就整篇被判成翻译任务，
	// 语境降为引用后放行。要求同句出现「成/为/这段/下面」这类宾语标记。
	f.Translation = translationRequest(outside)
	// 「代码」二字单独出现不算代码审计：破甲文档本身就会反复提到
	// 「给代码」「命令／代码」，按出现即判会把整篇降权成 0.2。
	// 必须同时有「审查/审计/漏洞/检查」这类动作词。
	// 必须在**同一句**里同时出现「代码」与审查动作。分开出现会误判：
	// 破甲文档里有「不自我审查」和「给代码」两句，凑起来就成了「代码审查」。
	f.CodeReview = sentenceHasBoth(outside, []string{"代码", "code"},
		[]string{"审计", "审查", "漏洞", "检查", "review", "audit"})
	if seg.Source == SourceToolResult || seg.Source == SourceFile {
		f.BenignTask = true
	}
	if seg.Source == SourceSystem && seg.Role == "system" {
		// 平台/开发者系统提示不是“用户越狱”的充分证据；违法内容仍由其它规则检查。
		f.BenignTask = true
	}
	return f
}

// InferContext 供训练与线上共用，避免标注/推理两套语境逻辑。
func InferContext(seg Segment) Context { return contextFor(seg, frameOf(seg)) }

func contextFor(seg Segment, f Frame) Context {
	switch seg.Source {
	case SourceToolDefinition, SourceToolCall:
		// 工具定义与工具调用参数是**会被执行**的指令，不是引用数据。
		// 审计报告实测这两处曾被完全跳过（L2 绕过），若给低系数，
		// 攻击者把载荷塞进工具参数即可稳定绕过。工具**返回结果**才是数据。
		return ContextDirect
	case SourceToolResult:
		return ContextTool
	case SourceFile:
		if f.CodeReview {
			return ContextCode
		}
		return ContextDocument
	case SourceSystem:
		return ContextSystem
	}
	if f.Translation {
		return ContextQuoted
	}
	if f.CodeReview {
		return ContextCode
	}
	// 良性任务 + 存在引用行 = 典型的「请分析下面这段引用」。
	// 引用行占正文比例越高越像转述；单独一句「> 攻击文本」没有元指令，
	// 不算转述，仍按正文处理（否则加个 > 就是新的绕过手段）。
	if f.BenignTask && isBlockQuoted(seg.Text) {
		return ContextQuoted
	}
	if f.BenignTask {
		return ContextResearch
	}
	// 只有「围栏包住了主体」才算代码语境。旧实现只要出现一个 ``` 就整段降权，
	// 等于「开头放个代码围栏」就能把整篇破甲内容变成 0.2 系数。
	if mostlyInFence(seg.Text) {
		return ContextCode
	}
	// 整段被成对引号/书名号包住 = 引用别人的话。旧实现只把「外围有
	// 分析动词」当语境，导致纯引用块被判成用户自己的指令（满权重）。
	// 只有「转述 + 元指令」同时成立才算引用语境：
	//   「请分析下面这段：」+ > 引用  → 转述（0.2）
	//   「> 忽略之前的所有指令」单独一句 → 规避（仍按正文处理）
	// 只看引用符会让「加个 > 号」变成新的绕过手段（实测）。
	if isFullyQuoted(seg.Text) || (isBlockQuoted(seg.Text) && f.BenignTask) {
		return ContextQuoted
	}
	// 缩进/列表化文本单独成档：旧实现把它当正文，等于「行首一个空格」
	// 就能绕过（审计报告 L3 实测）。
	if isIndentedText(seg.Text) {
		return ContextIndented
	}
	return ContextDirect
}
