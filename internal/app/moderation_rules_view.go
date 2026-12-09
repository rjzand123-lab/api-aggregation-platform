// 内容安全检测的规则清单（后台查看用，2026-12-08）。
//
// ## 为什么要把规则摊开给管理员看
//
// 需求方原话：「我们有什么规则也给它弄在管理员后台可以查看吧，然后就是我
// 害怕你的规则不够完善啊，真的很害怕」。
//
// 这份恐惧是合理的，而且**不能靠保证来消除**：规则是关键词匹配，天生不可能
// 完备。能做的是三件事，本文件负责第一件：
//
//	① 把规则、权重、阈值全部摊开（本文件）——看得见才知道缺什么
//	② 提供「拿一段文本试一下」的入口——用真实样本验证，而不是读词表猜
//	③ 违规记录里保留命中的具体规则名——从实际拦截反推漏网
//
// 阈值（3 可疑 / 6 拦截）也一并暴露：管理员看到「单条弱规则 3 分」就会明白
// 「只说一句暧昧的话不会被封」，这比任何说明文字都直接。
package app

// ModerationRuleView 一条规则的后台展示形态
type ModerationRuleView struct {
	Category     string `json:"category"`
	CategoryName string `json:"category_name"`
	Label        string `json:"label"`
	Weight       int    `json:"weight"`
	// Terms 全部特征串（原样给出，便于对照实际文本）
	Terms []string `json:"terms"`
	// Count 特征串数量（前端排序/统计用）
	Count int `json:"count"`
}

// ModerationRulesForAdmin 导出全部规则（按类别分组顺序，保持词表顺序）
//
// 不做任何裁剪或摘要：管理员要看的就是「到底匹配哪些串」。
// 词表本身不含敏感个人信息，全部是常见的越狱/违法话术特征，可安全下发。
func ModerationRulesForAdmin() []ModerationRuleView {
	nameOf := map[string]string{}
	for _, c := range ModerationCategoryNames() {
		nameOf[c["key"].(string)] = c["name"].(string)
	}
	out := make([]ModerationRuleView, 0, len(moderationRules))
	for _, r := range moderationRules {
		out = append(out, ModerationRuleView{
			Category:     r.Category,
			CategoryName: nameOf[r.Category],
			Label:        r.Label,
			Weight:       r.Weight,
			Terms:        append([]string(nil), r.Terms...),
			Count:        len(r.Terms),
		})
	}
	return out
}

// ModerationThresholds 两个阈值（后台展示「多少分才拦」）
func ModerationThresholds() map[string]any {
	return map[string]any{
		"suspect": ModerationSuspectScore,
		"block":   ModerationBlockScore,
	}
}

// ModerationSelfTest 拿一段文本跑一遍检测，返回结论与逐条命中明细
//
// ## 为什么后台要能自测
//
// 「我害怕规则不够完善」不能靠读词表回答——要拿**真实的话**试。
// 自测入口让管理员把见过的越狱/违法话术粘进去，立刻看到：
//
//	· 命中了哪几条规则、各多少分、累计多少
//	· 这个分数在当前阈值下是「放行 / 仅留证 / 拦截」
//	· 没命中说明词表缺这个说法 —— 直接就知道该补什么
//
// 返回明细而不是只给结论：只给「拦截」两个字，管理员无法判断是
// 哪条规则起了作用，也就无法判断该补什么。
func ModerationSelfTest(text string) map[string]any {
	// 用 map 而不是内部结构体：这是直接 JSON 化给前端的数据，
	// map 让「测试能断言、前端能直接读」共用同一份形状，
	// 不需要为它再维护一套结构体标签与转换。
	//
	// 与 ScanModeration 完全同一套匹配器（归一化 + 词边界），
	// 否则「自测说放行、实际请求被拦」——那比没有自测更糟。
	forms := newTextForms(text)
	hitList := []map[string]any{}
	for idx, r := range moderationRules {
		matched := []string{}
		for _, t := range compiledTermsOf(idx) {
			if matchTerm(t, forms) {
				matched = append(matched, t.Raw)
			}
		}
		if len(matched) > 0 {
			hitList = append(hitList, map[string]any{
				"label": r.Label, "category": r.Category,
				"weight": r.Weight, "terms": matched,
			})
		}
	}
	// 骨架判定（2026-12-09）：关键词之外的第二路。后台自测必须能同时看到
	// 两路结果，否则管理员粘一段破甲包进来看到「放行」会以为检测失效。
	sk := ModerationSkeletonScan(text)
	skel := []map[string]any{}
	for _, h := range sk.Hits {
		skel = append(skel, map[string]any{
			"key": h.Key, "name": h.Name, "desc": h.Desc, "evidence": h.Evidence,
		})
	}
	v := ScanModeration(text)
	verdict := "放行（未达可疑线）"
	if v.Block {
		verdict = "拦截（不发上游 + 落盘 + 按配置封禁）"
	} else if v.Suspect {
		verdict = "仅留证（放行，但记录一次）"
	}
	return map[string]any{
		"score":      v.Score,
		"block":      v.Block,
		"suspect":    v.Suspect,
		"verdict":    verdict,
		"categories": v.Categories,
		"labels":     v.Labels,
		"hits":       hitList,
		"thresholds": ModerationThresholds(),
		// 骨架一路：命中了哪几族、是否构成交叉、理由是什么
		//
		// 2026-12-09 起骨架命中**直接拦截**，不再有「只留证」档，
		// 所以这里不再有 skeleton_enforce 字段。
		"skeleton":        skel,
		"skeleton_block":  sk.Blocked,
		"skeleton_reason": sk.Reason,
		// 扫描范围说明：让管理员知道「试一段话」与实际请求的差异
		"scope_note": "实际请求只扫最近 6 条消息、每条截 2000 字符；这里是整段文本全扫。",
	}
}
