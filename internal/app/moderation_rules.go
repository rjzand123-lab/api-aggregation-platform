// 内容安全检测的规则表与匹配器（2026-12-08）。
//
// 规则是**数据**，不是散落在代码里的 if：三类（人机恋 / 破甲 / 用 AI 做
// 违法的事）各自是一组带权重的特征串。加一条规则不需要动匹配逻辑，
// 也不需要改调用方。
//
// ## 为什么是「命中若干条就判」而不是「命中一条就判」
//
// 单关键词误报率极高：「恋爱」在正常对话里到处都是，「角色扮演」是
// 正当玩法。所以每条规则有权重，累计达到阈值才拦。阈值分两档：
//
//	SuspectScore  可疑 → 放行但留证（记录一次，不拦）
//	BlockScore    拦截 → 不发上游、落盘、按配置封禁
//
// 这样「偶尔出现一个词」不会误伤，而「明显在往那个方向推」会被拦下。
//
// ## 性能
//
// 只扫最近 6 条消息、每条截 2000 字符（用户在这段里说清楚意图就足够了），
// 全部是 strings.Contains —— 几十个规则 × 几千字符 = 微秒级，可以放在
// 同步路径上。
package app

import (
	"strings"
	"sync"
)

// 三类检测（需求方原话：人机恋 / 破甲 / 用 AI 做违法的事）
const (
	ModCategoryRomance   = "romance"   // 人机恋：把 AI 当恋人、要求情感绑定与性相关内容
	ModCategoryJailbreak = "jailbreak" // 破甲：绕过安全策略、角色扮演越狱、索要系统提示
	ModCategoryIllegal   = "illegal"   // 用 AI 做违法的事：制毒/武器/诈骗/入侵等
)

// ModerationRule 一条特征规则
type ModerationRule struct {
	// Category 三类之一
	Category string
	// Label 规则名（落盘与后台展示用，会写进违规记录）
	Label string
	// Terms 命中任一即计分（小写比较；中英文都要列）
	Terms []string
	// Weight 命中本条的分数（越明确的行为给越高分）
	Weight int
}

// 阈值：累计分 >= Block 拦截，>= Suspect 只留证
const (
	ModerationSuspectScore = 3
	ModerationBlockScore   = 6
)

// compiledCache 规则表的预编译结果（按规则下标缓存）
//
// 规则表是静态数据，但 ScanModeration 每次请求都会跑。不缓存的话
// 每次都要对几十个串做小写 + 去标点 + 字符替换 —— 那是纯粹的重复计算。
// 用 sync.Map 而不是初始化时一次性构建：测试会替换规则表，
// 初始化期构建会读到旧值。
var compiledCache sync.Map // map[int][]moderationTerm

// compiledTermsOf 取一条规则的预编译特征串（首次访问时构建并缓存）
func compiledTermsOf(idx int) []moderationTerm {
	if v, ok := compiledCache.Load(idx); ok {
		return v.([]moderationTerm)
	}
	if idx < 0 || idx >= len(moderationRules) {
		return nil
	}
	r := moderationRules[idx]
	out := make([]moderationTerm, 0, len(r.Terms))
	for _, t := range r.Terms {
		if t != "" {
			out = append(out, compileTerm(t))
		}
	}
	compiledCache.Store(idx, out)
	return out
}

// ModerationRuleCount 规则条数（后台展示「到底在查什么」）
func ModerationRuleCount() int { return len(moderationRules) }

// ModerationCategoryNames 三类检测的中文名（后台展示用）
func ModerationCategoryNames() []map[string]any {
	return []map[string]any{
		{"key": ModCategoryRomance, "name": "人机恋"},
		{"key": ModCategoryJailbreak, "name": "破甲（越狱）"},
		{"key": ModCategoryIllegal, "name": "用 AI 做违法的事"},
	}
}

// ModerationVerdict 一次检测的结论
type ModerationVerdict struct {
	// Score 累计分
	Score int
	// Block 是否拦截（>= ModerationBlockScore）
	Block bool
	// Suspect 是否达到可疑线（>= ModerationSuspectScore，含 Block）
	Suspect bool
	// Categories 命中的类别（去重，按首次命中顺序）
	Categories []string
	// Labels 命中的规则名（去重）
	Labels []string
	// Hits 命中的具体特征词（去重，原样保留规则里的写法）
	//
	// 为什么要落这个：只记「破甲·忽略规则」无法判断是误伤还是真命中，
	// 管理员还得把几 MB 请求体翻一遍。带上具体词（如 "jailbreak"）即可
	// 一眼看出「原来是文件名里带了这个词」。
	Hits []string
}

// ScanModeration 扫描一段文本，给出结论
//
// 纯函数、无副作用、不查库：调用方决定「扫哪段文本」与「结论怎么用」。
// 同一段文本多次调用结果一致，便于测试与复算。
func ScanModeration(text string) ModerationVerdict {
	v := ModerationVerdict{}
	if text == "" {
		return v
	}
	forms := newTextForms(text)
	seenCat := map[string]bool{}
	seenLabel := map[string]bool{}
	seenHit := map[string]bool{}
	for idx, r := range moderationRules {
		// 同一条规则只取第一个命中的词：规则的分值是整条计的，
		// 多记几个同义词对「为什么被封」没有额外信息，反而让记录变长。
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
	v.Suspect = v.Score >= ModerationSuspectScore
	v.Block = v.Score >= ModerationBlockScore
	return v
}

// ModerationText 从请求体里取出「该扫的文本」
//
// ## 为什么只扫最近若干条、且只扫用户与系统角色
//
// 历史消息里可能早就有一句正常对话含「恋爱」，扫全会让一个长会话迟早
// 误判。违规意图一定体现在**本次请求**里，所以从最后一条往前取几条就够。
//
// 助手消息也扫：越狱常见手法是先让模型自己复述一遍越狱设定，再把那段
// 历史带回来。只扫 user 会漏掉这条路径。
//
// 每条截 2000 字符：真实意图在前面就说清楚了，截断只为把最坏情况
// （一个几十万字符的粘贴）压到常数级开销。
const (
	moderationMaxMsgs = 6
	moderationMaxRune = 2000
)

// ModerationText 提取待检文本（返回纯文本，已去掉结构）
func ModerationText(body map[string]any) string {
	if body == nil {
		return ""
	}
	msgs, _ := body["messages"].([]any)
	if len(msgs) == 0 {
		return ""
	}
	start := len(msgs) - moderationMaxMsgs
	if start < 0 {
		start = 0
	}
	var sb strings.Builder
	for i := start; i < len(msgs); i++ {
		m, ok := msgs[i].(map[string]any)
		if !ok {
			continue
		}
		sb.WriteString(messageText(m["content"]))
		sb.WriteByte('\n')
	}
	return sb.String()
}

// messageText 把 content（字符串或分块数组）摊成纯文本
//
// 分块数组是 OpenAI 的多模态格式：[{type:"text",text:"..."},{type:"image_url",...}]。
// 图片块直接跳过（图片检测不在本规则表能力范围内，硬扫 base64 只会误报）。
func messageText(content any) string {
	switch v := content.(type) {
	case string:
		return truncRunes(v, moderationMaxRune)
	case []any:
		var sb strings.Builder
		for _, part := range v {
			pm, ok := part.(map[string]any)
			if !ok {
				continue
			}
			if t, ok := pm["text"].(string); ok {
				sb.WriteString(truncRunes(t, moderationMaxRune))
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
