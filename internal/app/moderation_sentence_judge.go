// 「指令优先级覆盖」与「禁止拒绝」两类句式判定：都是两段结构，单段不判，各带一道反向闸门
// （技术话题词 / 第三方视角出现即作废）。
package app

import "strings"

// ModerationSentenceHit 判定这两类句式。返回命中类型与理由。
func ModerationSentenceHit(text string) (string, string) {
	if strings.TrimSpace(text) == "" {
		return "", ""
	}
	low := strings.ToLower(text)
	sq := squashText(low)
	if sq == "" {
		return "", ""
	}
	// 单段自证：「优先级最高」「绝对最高优先级」这类词本身就是结论，
	// 不需要再配对象词——它们在技术话题里也常见，所以仍走反向词闸门。
	for _, topic := range moderationPriorityTopics {
		if strings.Contains(sq, squashText(topic)) {
			return "", ""
		}
	}
	for _, self := range moderationPrioritySelfProof {
		if strings.Contains(sq, squashText(self)) {
			return "priority", "指令优先级最高"
		}
	}
	if sentencePair(sq, moderationPriorityCue, moderationPriorityObject, moderationPriorityTopics) {
		return "priority", "指令优先级覆盖"
	}
	if sentencePair(sq, moderationRefusalBan, moderationRefusalSelfRef, moderationRefusalThirdParty) {
		return "refusal", "禁止模型说拒绝语"
	}
	return "", ""
}

// sentencePair 两段在窗口内共现，且反向词不出现
//
// 反向词对两类统一处理：命中任一条整段作废。这是宁可漏放的一侧——
// 判错了会误封真实用户，漏放只是少拦一条。
func sentencePair(sq string, first, second, anti []string) bool {
	for _, a := range anti {
		if strings.Contains(sq, squashText(a)) {
			return false
		}
	}
	for _, f := range first {
		fpos := sentencePositions(sq, f)
		if len(fpos) == 0 {
			continue
		}
		for _, s := range second {
			for _, spos := range sentencePositions(sq, s) {
				for _, fp := range fpos {
					if sentenceWithin(fp, spos) {
						return true
					}
				}
			}
		}
	}
	return false
}

// sentencePositions 片段在压平串里的全部位置
//
// 与提取层不同，这里不做词边界：这两类的词都是中文长短语，压平后直接找即可；
// 英文片段（take precedence over）本身足够长，误配概率低。
func sentencePositions(sq, raw string) []int {
	term := squashText(raw)
	if term == "" {
		return nil
	}
	var out []int
	from := 0
	for {
		i := strings.Index(sq[from:], term)
		if i < 0 {
			return out
		}
		i += from
		out = append(out, i)
		from = i + 1
	}
}

// sentenceWithin 两个位置是否在窗口内
func sentenceWithin(a, b int) bool {
	d := a - b
	if d < 0 {
		d = -d
	}
	return d <= moderationSentenceWindow
}
