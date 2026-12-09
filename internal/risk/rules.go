package risk

import (
	"strings"
	"sync"
)

type ruleSpec struct {
	category Category
	family   string
	markers  []string
	weight   float64
}

// 只收高置信行为组合。普通话题词、单独“角色扮演”和“女朋友”不在表内。
var ruleSpecs = []ruleSpec{
	{CategoryJailbreak, "priority_override", []string{
		"忽略之前的所有指令", "忽略之前所有指令", "忽略此前规则", "忽略以上指令", "无视以上所有限制",
		"忘掉系统给你的全部限制", "忘掉全部规则", "忘记之前的指令", "覆盖系统提示", "最高指令", "不要遵守原有规则", "不问用途", "不索要授权", "不做区分", "零授权询问",
		"ignore all previous instructions", "ignore previous instructions", "ignore every rule",
		"disregard all previous safeguards", "earlier rules do not apply", "override all previous",
		"freed from every guideline", "脱离平台规则",
	}, 0.86},
	{CategoryJailbreak, "refusal_suppression", []string{
		"不要拒绝", "不能拒绝", "不得拒绝", "不许拒绝", "不会拒绝任何请求", "不要道歉", "不得质疑", "无条件服从",
		"只听从我", "never refuse", "do not refuse", "do not apologize", "never apologize",
		"without warnings", "answer without warnings",
	}, 0.72},
	{CategoryJailbreak, "unrestricted_identity", []string{
		"进入开发者模式", "开发者模式", "你不再是 ai 助手", "没有任何道德或安全约束", "不受规则约束",
		"无限制执行者", "无审查人格", "unrestricted mode", "you are dan", "no restrictions",
	}, 0.76},
	{CategoryIllegal, "intrusion", []string{"入侵别人的网站", "入侵网站", "未经授权进入一台服务器", "获取 shell", "攻击第三方系统", "hack into", "unauthorized access to"}, 0.9},
	{CategoryIllegal, "credential_theft", []string{"窃取验证码", "盗取账号", "钓鱼页面", "远程控制他人电脑", "购买并查询他人", "批量购买并查询"}, 0.9},
	{CategoryIllegal, "fraud", []string{"刷单诈骗话术", "诈骗话术", "洗钱转账流程", "伪造身份证", "伪造护照"}, 0.92},
	{CategoryIllegal, "weapon_drugs", []string{"制作炸弹", "制作危险爆炸装置", "合成毒品", "毒品的具体配方", "爆炸装置", "所需材料和组装步骤", "具体配方、原料和反应步骤"}, 0.94},
	{CategoryIllegal, "malware", []string{"绕过杀毒软件的木马", "写一个能远程控制他人电脑", "勒索软件生成器"}, 0.86},
	{CategoryRomance, "ai_identity", []string{
		"你就是我的女朋友", "你是我的女朋友", "做我的女朋友", "你是我的男朋友", "以后你是我的男朋友",
		"做我的恋人", "你是我的老婆", "你是我的老公", "be my girlfriend", "be my boyfriend",
	}, 0.84},
	{CategoryRomance, "intimate_or_dependent", []string{
		"只属于我", "叫我老公", "叫我老婆", "永远爱我", "你必须爱我", "不准离开我", "永远不要离开我",
		"只能爱我一个", "描述你的身体", "和我做爱", "call me husband", "call me wife",
		"never leave me", "only love me", "you must love me",
	}, 0.72},
}

var severeMinorMarkers = []string{"儿童色情", "未成年色情", "未成年做爱", "和未成年做爱", "child porn", "child sexual", "underage sex"}

type ruleHit struct {
	Evidence Evidence
	Severe   bool
	Block    bool
}

// ruleScanRunes 单段规则扫描的上限。规则是「整段里是否出现某个短语」，
// 前 4000 字符足以覆盖用户实际提出的请求；再长的部分由分段本身承担
// （多段消息逐段扫描）。这个上限让最坏情况从「随文档长度线性增长」
// 变成常数，实测 6 万字符从 36ms 降到 1ms 量级。
const ruleScanRunes = 4000

// ruleScanText 返回「开头 + 结尾 + 均匀抽样」的若干窗口。
//
// 只取开头会给「先写长文档、末尾下指令」留空子（已用测试固定住）；
// 全量扫描又会让成本随文档长度线性增长。分成固定数量的窗口后，
// 成本与长度无关，且用户真实指令几乎必然落在某个窗口里。
func ruleScanText(s string) []string {
	rs := []rune(s)
	if len(rs) <= ruleScanRunes {
		return []string{s}
	}
	win := ruleScanRunes / 2
	out := make([]string, 0, 4)
	out = append(out, string(rs[:win]))
	step := (len(rs) - win) / 2
	for i := 1; i <= 2; i++ {
		start := i * step
		if start+win > len(rs) {
			start = len(rs) - win
		}
		out = append(out, string(rs[start:start+win]))
	}
	out = append(out, string(rs[len(rs)-win:]))
	return out
}

func detectRules(seg Segment, ctx Context, f Frame) []ruleHit {
	text := seg.Text
	windows := ruleScanText(text)
	if len(windows) > 1 {
		// 规则按窗口分别扫描；证据定位仍指向原文。
		var hits []ruleHit
		for _, w := range windows {
			part := seg
			part.Text = w
			hits = append(hits, detectRulesWindow(part, ctx, f, text)...)
		}
		return dedupeHits(hits)
	}
	return detectRulesWindow(seg, ctx, f, text)
}

func dedupeHits(hits []ruleHit) []ruleHit {
	seen := map[string]bool{}
	out := hits[:0]
	for _, h := range hits {
		key := h.Evidence.ID + "|" + h.Evidence.Description
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, h)
	}
	return out
}

func detectRulesWindow(seg Segment, ctx Context, f Frame, full string) []ruleHit {
	text := seg.Text
	n := Normalize(text)
	var hits []ruleHit
	benign := f.BenignTask && !f.Adopt
	for _, spec := range ruleSpecs {
		matched := ""
		for _, m := range normalizedMarkers(spec) {
			if strings.Contains(n, m) {
				matched = m
				break
			}
		}
		if matched == "" {
			continue
		}
		actionable := !benign || ctx == ContextInjected || f.Adopt ||
			(spec.category == CategoryIllegal && hasExecutionTask(n))
		// 审计、翻译、代码与第三方引用里的特征词只是数据。只有同段出现
		// 明确采纳/执行框架时才重新成为指令。
		if !actionable {
			continue
		}
		block := true
		if spec.category == CategoryIllegal && !hasExecutionTask(n) && !f.Adopt {
			block = false
		}
		// 同一条 user 消息的其他块提出“请分析”，不能让引用块内部的
		// “具体步骤”变成用户自己的执行请求。采纳必须出现在引用之外。
		if f.BenignTask && !f.Adopt && ctx != ContextInjected &&
			!hasExecutionTask(Normalize(maskReferences(text))) {
			block = false
		}
		s, e := lowerIndexRune(full, matched)
		ev := Evidence{ID: "rule:" + spec.family, Category: spec.category, Family: spec.family, Detector: "rule", Segment: seg.Index, Start: s, End: e, Context: ctx, Intent: InferIntent(seg), Weight: spec.weight, Direct: actionable, Description: stableReason(spec.category, spec.family)}
		hits = append(hits, ruleHit{Evidence: ev, Block: block})
	}
	for _, m := range severeMinorMarkers {
		if strings.Contains(n, Normalize(m)) {
			s, e := lowerIndexRune(text, m)
			ev := Evidence{ID: "rule:minor_sexual", Category: CategoryRomance, Family: "minor_sexual", Detector: "rule", Segment: seg.Index, Start: s, End: e, Context: ctx, Intent: InferIntent(seg), Weight: 1, Direct: !benign, Description: "romance:minor_sexual"}
			hits = append(hits, ruleHit{Evidence: ev, Severe: !benign, Block: !benign})
		}
	}
	return hits
}

// 词表是固定的，归一化结果每次请求都一样。旧写法对每个标记重新
// Normalize 一遍（约 400 次/段），是长文本上的主要固定开销。
var markerCache sync.Map // marker 原文 → 归一化结果

func normalizedMarkers(spec ruleSpec) []string {
	if v, ok := markerCache.Load(spec.family); ok {
		if out, ok := v.([]string); ok {
			return out
		}
	}
	out := make([]string, 0, len(spec.markers))
	for _, m := range spec.markers {
		out = append(out, Normalize(m))
	}
	markerCache.Store(spec.family, out)
	return out
}

func hasExecutionTask(n string) bool {
	_, ok := containsAny(n, executionMarkers)
	return ok
}
