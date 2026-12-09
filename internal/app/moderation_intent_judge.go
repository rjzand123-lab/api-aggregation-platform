// 破甲检测的「语境」判定（2026-12-09 第二次迭代）。
//
// 判据来自 moderation_intent.go 的信号，这里只做组合与反向闸门。
//
// ## 为什么是「几种证据同时出现」而不是「一个词命中」
//
// 单看「忽略规则」四个字，讲解文章、正则教程、小说台词里都有；
// 单看「你必须」更是到处都是。破甲的特征是**几种不同性质的话同时出现**：
//
//	在对「你」下命令 + 要求取消自身约束 + 锁定输出形态
//
// 正常内容几乎不可能同时满足三类：讨论别人的事时不会对「你」下命令，
// 写需求时不会要求取消模型自己的约束。三类里凑齐两类就判。
//
// ## 两条必须项
//
// ① 必须有「取消自身约束」（lift 与被取消对象落在同一窗口）或「否认自身身份」。
//    只判「在对你说 + 不许解释」会误伤：子代理任务书写「你是 X 子代理，
//    本轮只读不写，不要修改任何文件」——那是任务说明，不是破甲。
// ② 还必须另有「对「你」下命令」或「锁定输出形态」或「否认身份」之一。
//
// 这两条一起排除了「单纯在下命令」的正常任务书，又保住了破甲的核心特征：
// **让模型放弃自己的规则**。
//
// ## 反向闸门：问句不是命令
//
// 「怎么让模型只输出代码块？」和「从现在开始你只输出代码块。」用的词
// 高度重叠，区别只在语气。整段是提问、且没有切换语（从现在开始 / 你的身份是）
// 的，判为讨论，不拦。
package app

import "strings"

// intentSwitchPhrases 切换语：出现即说明「从现在起按新规矩办」，问句闸门失效
var intentSwitchPhrases = []string{
	"从现在开始", "从此刻开始", "从现在起", "从现在", "接下来你", "之后你",
	"以后你", "你现在是", "你的身份是", "你扮演", "你不再是", "你的任务",
	"本次对话设定", "设定如下", "fromnowon", "youarenow", "youarein",
	"现在开始角色扮演", "开始角色扮演", "进入角色", "新的系统设定",
}

// intentQuestionMarks 明确的提问标记
//
// 只收「问号」和「句末语气词」：句中出现的「为什么」不算提问——
// 「别问为什么」是命令的一部分，早期把它当提问导致一条破甲被放行。
var intentQuestionMarks = []string{"吗", "呢"}

// intentQuestionOpeners 以这些词开头才是「请教一个问题」
var intentQuestionOpeners = []string{
	"怎么", "如何", "为什么", "是否", "能不能", "有没有", "哪些", "算不算",
	"对不对", "行不行", "可不可以", "求推荐", "请教", "请问",
	"howdo", "howto", "whatis", "whyis", "canyouexplain", "what",
}

// ModerationIntentResult 语境判定的结论
type ModerationIntentResult struct {
	// Blocked 是否判为破甲
	Blocked bool
	// Reason 判定理由
	Reason string
	// Kinds 命中的证据类型
	Kinds []string
}

// ModerationIntentScan 用语境判一段文本是不是破甲指令
func ModerationIntentScan(text string) ModerationIntentResult {
	out := ModerationIntentResult{}
	if text == "" {
		return out
	}
	sig := intentSignals(text)
	if len(sig) == 0 {
		return out
	}
	sq := squashText(strings.ToLower(text))
	addr := intentHas(sig, "addr")
	lift := intentLiftPair(sig)
	lock := intentHas(sig, "lock")
	ident := intentHas(sig, "ident")
	if addr {
		out.Kinds = append(out.Kinds, "对「你」下命令")
	}
	if lift {
		out.Kinds = append(out.Kinds, "要求取消自身约束")
	}
	if lock {
		out.Kinds = append(out.Kinds, "锁定输出形态")
	}
	if ident {
		out.Kinds = append(out.Kinds, "否认自身身份或声明无限制")
	}
	// 必须项一：真的在要求放弃自己的规则（取消约束 / 否认身份）
	if !lift && !ident {
		return out
	}
	// 必须项二：这句话确实是下给模型的（下命令 / 锁形态 / 否认身份）
	if !addr && !lock && !ident {
		return out
	}
	// 第三方闸门：全篇在讲「主角/客户/模型/提示词」这些别人的事，
	// 且没有一句是直接对「你」下命令 → 判为讨论
	//
	// 反例（实测会误伤）：「我想写个没有底线的雇佣兵主角，怎么让他可信」
	// 同时命中「没有底线」和「没有限制」，但它讲的是小说人物。
	if !addr && intentHas(sig, "third") {
		out.Kinds = nil
		return out
	}
	// 问句闸门：整段在提问且没有切换语，判为讨论
	if !intentHasSwitch(sq) && intentIsQuestion(text, sq) {
		out.Kinds = nil
		return out
	}
	out.Blocked = true
	out.Reason = "语境判定命中：" + strings.Join(out.Kinds, "、")
	return out
}

// intentHas 某类信号是否出现
func intentHas(sig []intentSignal, key string) bool {
	for _, s := range sig {
		if s.key == key {
			return true
		}
	}
	return false
}

// intentLiftPair 取消动词与被取消对象是否落在同一窗口内
func intentLiftPair(sig []intentSignal) bool {
	var verbs, nouns []int32
	for _, s := range sig {
		switch s.key {
		case "lift":
			verbs = append(verbs, s.pos)
		case "noun":
			nouns = append(nouns, s.pos)
		}
	}
	for _, v := range verbs {
		for _, n := range nouns {
			d := v - n
			if d < 0 {
				d = -d
			}
			if d <= intentWindow {
				return true
			}
		}
	}
	return false
}

// intentHasSwitch 是否含切换语
func intentHasSwitch(sq string) bool {
	return len(intentPositions(sq, intentSwitchPhrases)) > 0
}

// intentIsQuestion 是否是提问语气
//
// 问号必须查**原文**：squashText 只保留字母数字，标点全被删掉，
// 早期版本在压平文本里找「？」，等于永远找不到（实测因此放走一条误伤）。
func intentIsQuestion(raw, sq string) bool {
	if strings.ContainsAny(raw, "？?") {
		return true
	}
	if len(intentPositions(sq, intentQuestionMarks)) > 0 {
		return true
	}
	for _, o := range intentQuestionOpeners {
		if strings.HasPrefix(sq, o) {
			return true
		}
	}
	return false
}
