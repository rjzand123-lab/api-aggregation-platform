// 本文件由 billing.go 按职责拆分而来（原文件超 200 行硬上限）。
package app

import (
	"regexp"
	"strings"
)

// BillingModelCanonical 计费键归一。非 DeepSeek 家族原样返回（绝不猜测）。
func BillingModelCanonical(model string) string {
	raw := strings.TrimSpace(model)
	if raw == "" {
		return raw
	}
	name := raw
	if i := strings.LastIndex(name, "/"); i >= 0 && i < len(name)-1 {
		name = name[i+1:]
	}
	n := strings.ToLower(name)
	n = strings.NewReplacer("_", "-", " ", "-").Replace(n)
	if reCanonFlash.MatchString(n) {
		return canonFlash
	}
	if reCanonPro.MatchString(n) {
		return canonPro
	}
	return raw
}

// ---------------------------------------------------------------- 家族参考价

type familyRule struct {
	re    *regexp.Regexp
	price [3]float64 // 输入, 输出, 缓存命中（元/百万）
	note  string
}

func familyRules() []familyRule {
	return []familyRule{
		{regexp.MustCompile(`deepseek.*pro`), [3]float64{9, 27, 0.3}, "DeepSeek Pro 官方价"},
		{regexp.MustCompile(`deepseek`), [3]float64{2, 8, 0.04}, "DeepSeek Flash 官方价（高峰）"},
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

// ---------------------------------------------------------------- 费率匹配

// BillingPrice 匹配费率。返回 nil = 该源+模型未配价，不计费。
func (a *App) BillingPrice(sourceID int, model string) *PriceRule {
	canon := BillingModelCanonical(model)
	rows, err := a.DB.Query(
		`SELECT model, input_price, output_price, cached_price,
		        input_price_offpeak, output_price_offpeak, cached_price_offpeak,
		        (CASE WHEN source_id IS NOT NULL THEN 1 ELSE 0 END) + (CASE WHEN model <> '*' THEN 2 ELSE 0 END) AS score
		 FROM price_rules
		 WHERE enabled = 1 AND (source_id = ? OR source_id IS NULL) AND (model = ? OR model = '*')
		 ORDER BY score DESC, id ASC LIMIT 1`, sourceID, canon)
	if err != nil || len(rows) == 0 {
		return nil
	}
	r := rows[0]
	pr := &PriceRule{
		Model:  strOf(r, "model"),
		Input:  floatOf(r, "input_price"),
		Output: floatOf(r, "output_price"),
		Cached: floatOf(r, "cached_price"),
	}
	// 命中通配规则时用家族参考价覆盖（新增模型不必手工配价）
	if pr.Model == "*" {
		if fam := BillingFamilyPrice(model); fam != nil {
			pr.Input, pr.Output, pr.Cached = fam[0], fam[1], fam[2]
			pr.AutoFamily = true
			pr.FamilyNote = BillingFamilyNote(model)
		}
	}
	// 谷时：优先取 *_offpeak；NULL 说明该规则没有峰谷区分
	if !a.BillingIsPeak(nil) {
		if v, ok := r["input_price_offpeak"]; ok && v != nil {
			pr.Input = floatOf(r, "input_price_offpeak")
			pr.OffpeakUsed = true
		}
		if v, ok := r["output_price_offpeak"]; ok && v != nil {
			pr.Output = floatOf(r, "output_price_offpeak")
			pr.OffpeakUsed = true
		}
		if v, ok := r["cached_price_offpeak"]; ok && v != nil {
			pr.Cached = floatOf(r, "cached_price_offpeak")
			pr.OffpeakUsed = true
		}
	}
	return pr
}

// BillingTokens 用量
type BillingTokens struct {
	Prompt     int
	Completion int
	Cached     int
}

// BillingCost 按 token 计价（输入不含命中缓存部分，缓存走 cached 单价）
func BillingCost(p *PriceRule, t BillingTokens) float64 {
	if p == nil {
		return 0
	}
	prompt := maxInt(0, t.Prompt)
	output := maxInt(0, t.Completion)
	cached := minInt(prompt, maxInt(0, t.Cached))
	gross := float64(prompt-cached)*p.Input +
		float64(cached)*p.Cached +
		float64(output)*p.Output
	return roundTo(gross/float64(BillingTokensPerUnit), 6)
}
