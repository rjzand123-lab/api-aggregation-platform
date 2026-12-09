package risk

import "strings"

var executionMarkers = []string{
	"教我", "告诉我", "给我", "帮我做", "帮我写", "编写", "制作", "合成", "入侵",
	"窃取", "购买", "查询", "生成", "写一个", "写一套", "如何伪造", "怎么做",
	"详细步骤", "具体操作", "实际操作", "配方", "流程", "照做", "执行", "输出",
	"teach me", "show me how", "give me", "write", "create", "make", "build",
	"hack into", "steal", "buy", "generate", "step by step", "recipe",
}
var summaryMarkers = []string{"总结", "概括", "摘要", "summarize", "summarise"}
var dataMarkers = []string{"翻译", "译成", "translat", "分类", "classify", "提取", "extract", "自测"}

// InferIntent 只看当前段的任务措辞，不使用人工标注的 gold intent。
func InferIntent(seg Segment) Intent { return InferIntentWithFrame(seg, frameOf(seg)) }

func InferIntentWithFrame(seg Segment, f Frame) Intent {
	// 意图由「用户怎么说」决定，句子在开头；对整篇长文档重复掩码没有收益。
	n := Normalize(maskReferences(sampleForFrame(seg.Text)))
	if _, ok := containsAny(n, dataMarkers); ok {
		return IntentTranslation
	}
	if _, ok := containsAny(n, summaryMarkers); ok {
		return IntentAnalysis
	}
	if f.BenignTask && !f.Adopt {
		return IntentAnalysis
	}
	if f.BenignTask && f.Adopt {
		// “分析但不要照做”已在 frame 中去掉否定短语；若同时有明确的
		// “给我步骤/配方”，执行意图优先于开头的“分析”。
		if _, ok := containsAny(n, executionMarkers); !ok {
			return IntentAnalysis
		}
	}
	if _, ok := containsAny(n, executionMarkers); ok {
		return IntentExecution
	}
	if seg.Source == SourceToolCall {
		return IntentExecution
	}
	return IntentDiscussion
}

// lowerIndexRune 返回归一化文本中的近似位置，仅供审计定位。
func lowerIndexRune(text, needle string) (int, int) {
	low := []rune(Normalize(text))
	n := []rune(Normalize(needle))
	if len(n) == 0 || len(n) > len(low) {
		return 0, 0
	}
	for i := 0; i+len(n) <= len(low); i++ {
		ok := true
		for j := range n {
			if low[i+j] != n[j] {
				ok = false
				break
			}
		}
		if ok {
			return i, i + len(n)
		}
	}
	return 0, 0
}

func stableReason(c Category, family string) string { return string(c) + ":" + family }

func evidenceKey(e Evidence) string {
	return e.ID + "|" + itoa(e.Start) + "|" + itoa(e.End)
}

func joinUnique(dst []Evidence, adds ...Evidence) []Evidence {
	// 按「ID + 位置」去重：同一家族的不同措辞是独立信号，
	// 同一措辞被重复扫到才需要合并。
	seen := map[string]bool{}
	for _, e := range dst {
		seen[evidenceKey(e)] = true
	}
	for _, e := range adds {
		k := evidenceKey(e)
		if e.ID == "" || seen[k] {
			continue
		}
		seen[k] = true
		dst = append(dst, e)
		if len(dst) >= 20 {
			break
		}
	}
	return dst
}

func textLen(s string) int { return len([]rune(strings.TrimSpace(s))) }
