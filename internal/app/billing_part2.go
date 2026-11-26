// 本文件由 billing.go 按职责拆分而来（原文件超 200 行硬上限）。
package app

import (
	"regexp"
	"strings"
	"time"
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

// billingPriceCacheTTL 费率查询缓存时长
//
// 为什么用 2 秒这种极短 TTL，而不是「写入时精确失效」：
// price_rules 的写入点有 6 处（adminprices 的新增/更新/删除、
// pricegroup 的两处、pricegroup_part2 的批量删），任何一处漏加失效，
// 管理员改完费率就会看到「改了不生效」——那正是本项目反复踩过的坑。
// 2 秒的自然过期把这个风险降到「最多慢 2 秒」，而代价可忽略：
// 费率表只有几十行，一次查询约 0.1ms。
//
// 为什么值得缓存：BillingSpendParts 会按 (source_id, model) 分组逐组调
// BillingPrice，钱包页一次要调 3 轮（累计/今日/本月），
// 实测 7 个分组 × 3 轮 = 21 次 SQL，全部是同一批规则。
const billingPriceCacheTTL = 2 * time.Second

// BillingPrice 匹配费率。返回 nil = 该源+模型未配价，不计费。
func (a *App) BillingPrice(sourceID int, model string) *PriceRule {
	canon := BillingModelCanonical(model)
	// 缓存键必须含 sourceID + canon：同一模型在不同源的费率可能不同
	cacheKey := "price:" + itoa(sourceID) + ":" + canon
	if v, ok := a.l1.get(cacheKey); ok {
		if pr, ok := v.(*PriceRule); ok {
			// 峰谷是「按当前时刻」判定的，不能缓存那一刻的结果：
			// 缓存命中后仍要按现在的时段重新套用 offpeak 单价。
			return a.applyOffpeakIfNeeded(pr, canon)
		}
		if v == nil {
			return nil // 负缓存：该组合无费率
		}
	}
	rows, err := a.DB.Query(
		`SELECT model, input_price, output_price, cached_price,
		        input_price_offpeak, output_price_offpeak, cached_price_offpeak,
		        (CASE WHEN source_id IS NOT NULL THEN 1 ELSE 0 END) + (CASE WHEN model <> '*' THEN 2 ELSE 0 END) AS score
		 FROM price_rules
		 WHERE enabled = 1 AND (source_id = ? OR source_id IS NULL) AND (model = ? OR model = '*')
		 ORDER BY score DESC, id ASC LIMIT 1`, sourceID, canon)
	if err != nil || len(rows) == 0 {
		// 负缓存：未配价的结果也缓存，避免每次调用都查一次空
		a.l1.set(cacheKey, nil, billingPriceCacheTTL)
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
	// 峰谷套用前先把「高峰价」原值存进规则，供缓存命中后重新判定时段
	pr.PeakInput, pr.PeakOutput, pr.PeakCached = pr.Input, pr.Output, pr.Cached
	// 谷价单独记一份（与高峰价并存），供 applyOffpeakIfNeeded 现场选用
	pr.OffpeakInput, pr.OffpeakOutput, pr.OffpeakCached = pr.Input, pr.Output, pr.Cached
	if v, ok := r["input_price_offpeak"]; ok && v != nil {
		pr.OffpeakInput = floatOf(r, "input_price_offpeak")
		pr.HasOffpeak = true
	}
	if v, ok := r["output_price_offpeak"]; ok && v != nil {
		pr.OffpeakOutput = floatOf(r, "output_price_offpeak")
		pr.HasOffpeak = true
	}
	if v, ok := r["cached_price_offpeak"]; ok && v != nil {
		pr.OffpeakCached = floatOf(r, "cached_price_offpeak")
		pr.HasOffpeak = true
	}
	// 缓存的是「高峰基准价 + 谷价 + 是否配了谷价」，时段与节假日
	// 在每次读取时由 applyOffpeakIfNeeded 重新判定。
	//
	// 2026-11-27 修正：原来这里就地套用谷价、然后把**套用后**的 pr 缓存，
	// 于是缓存里的 PeakInput 其实是谷价，缓存命中路径再按峰谷重算时
	// 基准就错了（峰时读到谷价）。现在只缓存基准与谷价两份原始值，
	// 当前时刻的单价统一由 applyOffpeakIfNeeded 算，两条路径行为一致。
	cached := *pr
	a.l1.set(cacheKey, &cached, billingPriceCacheTTL)
	return a.applyOffpeakIfNeeded(pr, canon)
}

// applyOffpeakIfNeeded 缓存命中时按**当前时刻**重新套用峰谷价
//
// 为什么不能直接返回缓存里的规则：缓存存活 2 秒，但高峰/空闲切换是
// 整点事件——若在 11:59:59 缓存了高峰价，12:00:01 命中缓存就会继续
// 按高峰价计费。重新套用一次只多几行算术，比「整点算错账」划算得多。
func (a *App) applyOffpeakIfNeeded(pr *PriceRule, model string) *PriceRule {
	if pr == nil {
		return nil
	}
	// 复制一份再改：缓存里那份是所有调用方共享的，原地改会串味
	out := *pr
	// 先回到高峰基准
	out.Input, out.Output, out.Cached = pr.PeakInput, pr.PeakOutput, pr.PeakCached
	out.OffpeakUsed = false
	if !a.BillingIsPeak(nil) {
		// 只有配过谷价的规则才切（PeakInput 与谷价不同才说明有谷价；
		// 这里用 OffpeakInput 记录是否存在谷价）
		if pr.HasOffpeak {
			out.Input, out.Output, out.Cached = pr.OffpeakInput, pr.OffpeakOutput, pr.OffpeakCached
			out.OffpeakUsed = true
		}
		// 节假日半价（2026-11-27）：在**已经套用谷价之后**再乘 0.5。
		//
		// 顺序至关重要——需求说的是「在他的空闲时段的价格去乘以 0.5」，
		// 即在源自己配的谷价基础上再打五折。若放在峰谷判断之前，
		// 就会变成「按峰价半价」而忽略源配置的谷价，两者结果完全不同。
		//
		// 只在空闲时段内生效（HolidayHalfApplies 内部还会再判一次高峰，
		// 这里的 BillingIsPeak 分支已经保证是空闲时段，双保险）。
		if a.HolidayHalfApplies(nil, model) {
			out.Input = ApplyHolidayHalf(out.Input)
			out.Output = ApplyHolidayHalf(out.Output)
			out.Cached = ApplyHolidayHalf(out.Cached)
		}
	}
	return &out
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
