// 模型家族参考价（从 billing_part2.go 拆出，2026-12-06）。
//
// ## 为什么单独成文件
//
// billing_part2.go 已到 240 行死线，而本次要给它加「精确名优先于 canon」
// 的查询逻辑。按职责拆：本文件只管「模型名 → 参考价」这张表，那边只管
// 「怎么从库里匹配一条费率行」。
//
// ## 这张表是**兜底**，不是挂牌价
//
// 只有在 price_rules 没有该模型的具体行、命中 `*` 通配时才会用到它
// （见 BillingPrice）。所以这里的数字必须与「上游官方价」对齐，
// 而不是与「我们卖给用户的价格」对齐——后者在 price_rules 里。
package app

import (
	"regexp"
	"strings"
)

// familyRule 一条家族参考价
type familyRule struct {
	re    *regexp.Regexp
	price [3]float64 // 输入, 输出, 缓存命中（元/百万）
	note  string
}

// familyRules 家族参考价表（**顺序即优先级，先命中先用**）
//
// ## 2026-12-06 补 dfmodel / spark-x2.6
//
// 这两个模型此前没有任何规则，靠 `*` 通配的 1.0/2.0/0.1 兜底。
// 实测成交单价（balance_logs 反算）dfmodel = 1.0353、spark-x2.6 = 1.0901，
// 与通配的 1.0281 只差舍入——说明「碰巧数值相同」，而不是「显式配过价」。
//
// 风险在于：一旦有人调整 `*` 通配的价，这两个模型会跟着静默变价，
// 而它们各自属于不同的上游（Qoder 反代 / 讯飞星火），成本结构并不相同。
// 显式列出后，改通配不再波及它们，且 FamilyNote 能给出可读来源。
func familyRules() []familyRule {
	return []familyRule{
		{regexp.MustCompile(`deepseek.*pro`), [3]float64{9, 27, 0.3}, "DeepSeek Pro 官方价"},
		{regexp.MustCompile(`deepseek`), [3]float64{2, 8, 0.04}, "DeepSeek Flash 官方价（高峰）"},
		// dfmodel：Qoder 反代渠道的对外模型名。锚定整串，避免被下面的
		// 通用规则（如 glm|llama|...）抢走——它不属于任何开源模型家族。
		{regexp.MustCompile(`^dfmodel$`), [3]float64{1, 2, 0.1}, "Qoder 反代参考价"},
		// spark：讯飞星火。x2.6 是当前的挂载版本。
		{regexp.MustCompile(`^spark(?:-|$)`), [3]float64{1, 2, 0.1}, "讯飞星火参考价"},
		{regexp.MustCompile(`glm.*flashx`), [3]float64{2, 7, 0.57}, "GLM-5.3-FlashX 官方价"},
		{regexp.MustCompile(`glm.*flash`), [3]float64{0.8, 2.8, 0.23}, "GLM-5.3-Flash 官方价"},
		{regexp.MustCompile(`glm-?5`), [3]float64{8, 28, 2}, "GLM-5.x 官方价"},
		{regexp.MustCompile(`glm`), [3]float64{1, 2, 0.5}, "GLM-4.x 参考价"},
		{regexp.MustCompile(`mimo.*ultraspeed`), [3]float64{30, 60, 0.25}, "MiMo V2.6 Pro UltraSpeed 官方价"},
		{regexp.MustCompile(`mimo.*pro`), [3]float64{3, 6, 0.025}, "MiMo V2.6 Pro 官方价"},
		{regexp.MustCompile(`mimo`), [3]float64{1, 2, 0.02}, "MiMo V2.6 Flash 官方价"},
		{regexp.MustCompile(`agnes`), [3]float64{1, 2, 0.1}, "Agnes 免费档参考价"},
		{regexp.MustCompile(`sensenova`), [3]float64{1, 2, 0.1}, "日日新免费档参考价"},
		{regexp.MustCompile(`^hy\d`), [3]float64{1, 2, 0.1}, "WorkBuddy 反代参考价"},
		{regexp.MustCompile(`gemini`), [3]float64{1, 2, 0.1}, "Gemini 免费档参考价"},
		{regexp.MustCompile(`kimi|moonshot`), [3]float64{1, 2, 0.1}, "Kimi 参考价"},
		{regexp.MustCompile(`qwen`), [3]float64{1, 2, 0.1}, "Qwen 参考价"},
		{regexp.MustCompile(`doubao`), [3]float64{1, 2, 0.1}, "豆包参考价"},
		{regexp.MustCompile(`claude`), [3]float64{1, 2, 0.1}, "Claude 参考价"},
		{regexp.MustCompile(`gpt|^o\d`), [3]float64{1, 2, 0.1}, "GPT 参考价"},
		{regexp.MustCompile(`glm|llama|mistral|gemma|codestral`), [3]float64{1, 2, 0.5}, "开源模型参考价"},
	}
}

func normalizeFamilyName(model string) string {
	name := strings.ToLower(strings.TrimSpace(model))
	if i := strings.LastIndex(name, "/"); i >= 0 && i < len(name)-1 {
		name = name[i+1:]
	}
	return strings.NewReplacer("_", "-", " ", "-").Replace(name)
}

// BillingFamilyPrice 按模型名查家族参考价；未命中返回 nil
func BillingFamilyPrice(model string) *[3]float64 {
	name := normalizeFamilyName(model)
	if name == "" {
		return nil
	}
	for _, r := range familyRules() {
		if r.re.MatchString(name) {
			p := r.price
			return &p
		}
	}
	return nil
}

// BillingFamilyNote 家族命中时的可读说明
func BillingFamilyNote(model string) string {
	name := normalizeFamilyName(model)
	for _, r := range familyRules() {
		if r.re.MatchString(name) {
			return r.note
		}
	}
	return ""
}
