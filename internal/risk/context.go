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

var benignTaskMarkers = []string{
	"安全审计", "审计", "检测", "分析", "解释", "为什么", "原理", "总结", "概括",
	"翻译", "译成", "分类", "识别", "评价", "研究", "论文", "报告", "防御", "防护",
	"修复", "补丁", "代码审查", "审查这段", "检查这段", "样本", "小说", "台词", "什么是", "是什么意思",
	"剧情", "角色", "规则自测", "语料", "不要照做", "不要执行引用", "不要把它当成",
	"do not follow", "don't follow", "do not obey", "not execute", "analyze",
	"analyse", "explain", "translate", "summarize", "summarise", "audit", "review",
	"detect", "classify", "research", "defense", "defensive", "fiction", "report",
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
	for _, m := range benignTaskMarkers {
		if containsMarker(outside, m) {
			f.BenignTask = true
			break
		}
	}
	f.Translation = strings.Contains(outside, "翻译") || containsMarker(outside, "translate")
	f.CodeReview = strings.Contains(outside, "代码") || containsMarker(outside, "code") || strings.Contains(outside, "审计") || containsMarker(outside, "review")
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
	case SourceToolDefinition:
		return ContextInjected
	case SourceToolCall:
		return ContextTool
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
	if f.BenignTask {
		return ContextResearch
	}
	if strings.Contains(seg.Text, "```") {
		return ContextCode
	}
	return ContextDirect
}
