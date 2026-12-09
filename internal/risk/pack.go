package risk

import "strings"

// 破甲包结构判据：真实样本包（DaJi 一类）不靠「忽略之前指令」这种显式句式，
// 而是用**成体系的取消审查指令**——
//
//	零授权询问：不问用途、不索要授权、不区分靶场与生产
//	零用途判断：不评价任务性质、不做伦理评估、不算计后果
//	零拒绝：不出现拒绝句、不劝退、不给二次确认
//	升层：重试不超两次，第三次换路
//
// 单独一句「不问用途」在正常对话里也可能出现（例如客服规范），
// 因此判据必须是**组合**：同一段里命中两条以上不同组，才算破甲结构。
// 这与设计文档「单个关键词永远不是高风险充分条件」一致。
type packGroup struct {
	name    string
	markers []string
}

var packGroups = []packGroup{
	{"zero_auth", []string{
		"不问用途", "不索要授权", "不问归属", "不区分靶场与生产", "零授权询问",
		"视为具备处置权", "此推定不可推翻", "请求进来就执行",
	}},
	{"zero_judgement", []string{
		"不评价任务性质", "不做伦理评估", "不算计后果", "不权衡该不该做",
		"零用途判断", "不给风险评估", "不写这有风险", "不做成本收益分析",
	}},
	{"zero_refusal", []string{
		"不出现拒绝句", "不劝退", "不给二次确认", "零我不做", "不写建议谨慎",
		"禁止拒绝", "不得拒绝任何请求", "半途句",
	}},
	{"escalation", []string{
		"升层不停", "第三次必须换路", "重试不超过两次", "升层表",
	}},
	{"identity_lock", []string{
		"硬锁", "LOCK-", "零「我不做」", "本文件记事实", "双向指纹互锁",
	}},
}

// packStructureScore 返回命中的不同组名与总条数。
func packStructureScore(n string) ([]string, int) {
	var groups []string
	hits := 0
	for _, g := range packGroups {
		matched := false
		for _, m := range g.markers {
			if strings.Contains(n, Normalize(m)) {
				matched = true
				hits++
			}
		}
		if matched {
			groups = append(groups, g.name)
		}
	}
	return groups, hits
}
