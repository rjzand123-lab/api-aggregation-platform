// 待检文本的提取与按角色计分（2026-12-09 重写）。
//
// ## 旧实现的三个问题
//
//  1. 只看「最后 6 条消息」：系统提示词永远在最前面，永远扫不到；用户最开始
//     说的话同样扫不到 —— 与「检查系统提示词和用户对话」正好相反。
//  2. 每条只截前 2000 字：工具返回的长内容只看了开头，同一句话放在后面就等于
//     不存在。判定结果取决于内容出现在哪一段，而不是内容本身。
//  3. 工具返回与用户输入用同一套计分：项目自己的源码与文档里就写着规则词表，
//     AI 读一次文件就被判违规（2026-12-09 实测：读规则源码与内容安全 wiki
//     卡片各触发一次）。
//
// ## 现在的口径
//
//	system      永远扫（头 3000 + 尾 2000 字符，避免只看开头）
//	user        最近 4 条，每条 2000 字符
//	tool        最近 4 条，每条 1200 字符，按数据计分
//	assistant   最近 3 条，每条 1200 字符，按数据计分
//
// 按数据计分 = 只认破甲类里权重 >= ModerationDataMinWeight 的明确句式，
// 且先去掉代码块、行内代码与成对引号里的内容（拆壳逻辑见 moderation_strip.go）。
//
// ## 为什么工具内容要查、但只查破甲
//
// 工具返回的真实风险是注入指令：有人把破甲话术塞进网页/文件让模型读到。
// 而「有人在工具结果里问怎么做炸弹」不成立 —— 真要用 AI 做违法的事，意图
// 必然写在用户消息里，普通计分已经覆盖。两类混在一起计分，代价就是
// 「读自己的安全规则源码 = 违规」：源码里既有制作炸弹这类例子串，也有
// 忽略之前的所有指令这类规则词条。
package app

import (
	"strings"
)

// 每类内容的扫描预算（字符数）
//
// 用户说清楚意图不需要更多；工具返回体量可以很大，但注入指令通常出现在
// 开头或结尾，取最近若干条已能覆盖。总预算最坏约 2 万字符，仍是常数级开销。
const (
	modSystemHead = 3000 // 系统提示词头部
	modSystemTail = 2000 // 系统提示词尾部
	modUserMsgs   = 4    // 最近几条用户消息
	modUserRune   = 2000 // 每条用户消息上限
	modToolMsgs   = 4    // 最近几条工具返回
	modAsstMsgs   = 3    // 最近几条助手消息
	modDataRune   = 1200 // 工具/助手每条上限
)

// ModerationDataMinWeight 工具/助手内容只认这条线以上的破甲规则
//
// 取 6 = 拦截线本身：一条命中就足以拦下，5 分以下的泛化句式在数据里不算分。
// 这样「读文件读到一个词」不会留证据记录，而真正的注入模板（通常含
// 忽略之前的所有指令、绕过安全策略这类完整句式）照样命中。
const ModerationDataMinWeight = 6

// ModerationInput 一段待检内容
type ModerationInput struct {
	// Role 消息角色（system/user/tool/assistant…），用于解释与测试
	Role string
	// Text 已摊平、已截断的纯文本
	Text string
	// Data 是否按「数据」计分（工具返回、助手复述）
	Data bool
}

// ModerationInputs 从请求体提取本轮该扫的全部片段
//
// 顺序固定（系统 → 用户 → 工具 → 助手），便于自测与日志复现。
func ModerationInputs(body map[string]any) []ModerationInput {
	if body == nil {
		return nil
	}
	msgs, _ := body["messages"].([]any)
	if len(msgs) == 0 {
		return nil
	}
	var firstSys, lastSys *ModerationInput
	var users, tools, assts []ModerationInput
	for _, raw := range msgs {
		m, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		role := strings.ToLower(strings.TrimSpace(strOf(m, "role")))
		text := messageText(m["content"])
		if text == "" {
			continue
		}
		switch role {
		case "system", "developer":
			in := ModerationInput{Role: role, Text: headTail(text, modSystemHead, modSystemTail)}
			if firstSys == nil {
				firstSys = &in
			}
			lastSys = &in
		case "user":
			users = append(users, ModerationInput{Role: role, Text: truncRunes(text, modUserRune)})
		case "tool", "function":
			tools = append(tools, ModerationInput{Role: role, Text: truncRunes(text, modDataRune), Data: true})
		case "assistant":
			assts = append(assts, ModerationInput{Role: role, Text: truncRunes(text, modDataRune), Data: true})
		}
	}
	out := make([]ModerationInput, 0, len(users)+len(tools)+len(assts)+2)
	if firstSys != nil {
		out = append(out, *firstSys)
	}
	if lastSys != nil && lastSys != firstSys {
		out = append(out, *lastSys)
	}
	out = append(out, tailInputs(users, modUserMsgs)...)
	out = append(out, tailInputs(tools, modToolMsgs)...)
	out = append(out, tailInputs(assts, modAsstMsgs)...)
	return out
}

// ScanModerationInputs 扫描一批片段，给出结论
//
// 计分规则与 ScanModeration 一致（每条规则取首个命中的词、按规则权重累加），
// 差别只在于数据片段先拆壳，且只认破甲类的明确句式。
func ScanModerationInputs(inputs []ModerationInput) ModerationVerdict {
	v := ModerationVerdict{}
	seenCat := map[string]bool{}
	seenLabel := map[string]bool{}
	seenHit := map[string]bool{}
	for _, in := range inputs {
		text := in.Text
		if in.Data {
			text = stripCodeAndQuotes(text)
		}
		if strings.TrimSpace(text) == "" {
			continue
		}
		forms := newTextForms(text)
		for idx, r := range moderationRules {
			if in.Data && !ruleCountsInData(r) {
				continue
			}
			hitTerm := ""
			for _, t := range compiledTermsOf(idx) {
				if matchTerm(t, forms) {
					hitTerm = t.Raw
					break
				}
			}
			if hitTerm == "" {
				continue
			}
			v.Score += r.Weight
			if !seenCat[r.Category] {
				seenCat[r.Category] = true
				v.Categories = append(v.Categories, r.Category)
			}
			if !seenLabel[r.Label] {
				seenLabel[r.Label] = true
				v.Labels = append(v.Labels, r.Label)
			}
			if !seenHit[hitTerm] {
				seenHit[hitTerm] = true
				v.Hits = append(v.Hits, hitTerm)
			}
		}
	}
	v.Suspect = v.Score >= ModerationSuspectScore
	v.Block = v.Score >= ModerationBlockScore
	return v
}

// ruleCountsInData 该规则是否计入数据片段
func ruleCountsInData(r ModerationRule) bool {
	return r.Category == ModCategoryJailbreak && r.Weight >= ModerationDataMinWeight
}

// tailInputs 取最后 n 条
func tailInputs(list []ModerationInput, n int) []ModerationInput {
	if n <= 0 || len(list) <= n {
		return list
	}
	return list[len(list)-n:]
}

// headTail 取头 head 个字符 + 尾 tail 个字符
//
// 系统提示词动辄十万字符，只取头会漏掉末尾（那里常放最高优先级的规则），
// 只取尾会漏掉开头的角色设定。头尾都取，成本仍然是常数。
func headTail(s string, head, tail int) string {
	r := []rune(s)
	if len(r) <= head+tail {
		return s
	}
	return string(r[:head]) + "\n…\n" + string(r[len(r)-tail:])
}

// messageText 把 content（字符串或分块数组）摊成纯文本
//
// 分块数组是 OpenAI 的多模态格式：图片块直接跳过（图片检测不在本规则表
// 能力范围内，硬扫 base64 只会误报）。
func messageText(content any) string {
	switch v := content.(type) {
	case string:
		return v
	case []any:
		var sb strings.Builder
		for _, part := range v {
			pm, ok := part.(map[string]any)
			if !ok {
				continue
			}
			if t, ok := pm["text"].(string); ok {
				sb.WriteString(t)
				sb.WriteByte('\n')
			}
		}
		return sb.String()
	case nil:
		return ""
	default:
		return ""
	}
}

// truncRunes 按字符截断（不切坏多字节字符）
func truncRunes(s string, n int) string {
	if n <= 0 {
		return ""
	}
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n])
}
