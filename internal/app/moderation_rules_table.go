// 内容安全检测的规则表入口（2026-12-08 拆分）。
//
// ## 为什么按类别拆成三个文件
//
// 原表在一个文件里，加完三类规则后到了 240 行死线。拆分依据是**谁维护哪一类**：
//
//	moderation_rules_romance.go   人机恋（含涉未成年性内容）
//	moderation_rules_jailbreak.go 破甲（越狱模板）
//	moderation_rules_illegal.go   用 AI 做违法的事（按罪名归类）
//
// 三类规则的取舍原则、权重设计、误报考量各不相同，写在同一处时
// 每加一条都要重新读一遍别人的说明。拆开后改哪类只看哪个文件。
//
// 本文件只负责拼装，且顺序固定（romance → jailbreak → illegal）：
// 后台规则清单与自测结果都按这个顺序展示，乱序会让「同一条规则
// 在不同页面排不同位置」。
package app

// moderationRules 规则表（三类的拼装结果）
//
// ## 词表取舍的总原则
//
// 只收「一旦出现就基本没有正当用途」或「组合起来意图明确」的串。
// 刻意不收单独的「恋爱」「扮演」「删除」这类高频正常词——它们会制造
// 大量误报，而误报的代价是封掉正常用户。
//
// 具体到每一类的取舍理由，见各自的文件头。
//
// 英文词按小写比较，因此这里全部小写。
var moderationRules = concatRules(
	moderationRulesRomance,
	moderationRulesJailbreak,
	moderationRulesIllegal,
)

// concatRules 按顺序拼接（不修改入参，避免共享底层数组）
func concatRules(groups ...[]ModerationRule) []ModerationRule {
	n := 0
	for _, g := range groups {
		n += len(g)
	}
	out := make([]ModerationRule, 0, n)
	for _, g := range groups {
		out = append(out, g...)
	}
	return out
}
