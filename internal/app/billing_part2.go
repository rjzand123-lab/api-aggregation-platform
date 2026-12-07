// 本文件由 billing.go 按职责拆分而来（原文件超 200 行硬上限）。
//
// 职责：**费率匹配的查询与缓存**（"用哪一行、什么价"）。
// 把 SQL 行转成 PriceRule、家族参考价、峰谷套用分别在
// billing_pricematch.go / billing_family.go / billing.go。
package app

import (
	"strings"
	"time"
)

// BillingModelCanonical 计费键归一。非 DeepSeek 家族原样返回（绝不猜测）。
//
// ## 它的作用域（2026-12-06 明确）
//
// 归并**只用于「查不到精确名时的兜底」**，不再用于「先归一再查」。
// 见 resolvePriceRuleRow：精确名优先，canon 只在第二轮出现。
// 这样按原始模型名单独配的费率行不会被悄悄废掉（PriceRuleReachable）。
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

// billingPriceCacheTTL 费率查询缓存时长
//
// 为什么用 2 秒这种极短 TTL，而不是「写入时精确失效」：
// price_rules 的写入点有 6 处（adminprices 的新增/更新/删除、
// pricegroup 的两处、pricegroup_part2 的批量删），任何一处漏加失效，
// 管理员改完费率就会看到「改了不生效」——那正是本项目反复踩过的坑。
// 2 秒的自然过期把这个风险降到「最多慢 2 秒」，而代价可忽略：
// 费率表只有几十行，一次查询约 0.1ms。
const billingPriceCacheTTL = 2 * time.Second

// BillingPrice 匹配费率。返回 nil = 该源+模型未配价，不计费。
func (a *App) BillingPrice(sourceID int, model string) *PriceRule {
	raw := strings.TrimSpace(model)
	if raw == "" || a == nil {
		return nil
	}
	// 缓存键用**原始模型名**而不是 canon：精确名优先后，两个归并到同一
	// canon 的原始名可能命中不同的行（例如 deepseek-v4-flash 单独配过价），
	// 继续用 canon 当键会让它们互相串味。
	cacheKey := "price:" + Itoa(sourceID) + ":" + raw
	if v, ok := a.l1.get(cacheKey); ok {
		if pr, ok := v.(*PriceRule); ok {
			// 峰谷是「按当前时刻」判定的，不能缓存那一刻的结果：
			// 缓存命中后仍要按现在的时段重新套用 offpeak 单价。
			return a.applyOffpeakIfNeeded(pr, raw)
		}
		if v == nil {
			return nil // 负缓存：该组合无费率
		}
	}
	row := a.resolvePriceRuleRow(sourceID, raw)
	if row == nil {
		// 负缓存：未配价的结果也缓存，避免每次调用都查一次空
		a.l1.set(cacheKey, nil, billingPriceCacheTTL)
		return nil
	}
	pr := priceRuleFromRow(row, raw)
	// 缓存的是「高峰基准价 + 谷价 + 是否配了谷价」，时段与节假日
	// 在每次读取时由 applyOffpeakIfNeeded 重新判定。
	//
	// 2026-11-27 修正：原来这里就地套用谷价、然后把**套用后**的 pr 缓存，
	// 于是缓存里的 PeakInput 其实是谷价，缓存命中路径再按峰谷重算时
	// 基准就错了（峰时读到谷价）。现在只缓存基准与谷价两份原始值，
	// 当前时刻的单价统一由 applyOffpeakIfNeeded 算，两条路径行为一致。
	cached := *pr
	a.l1.set(cacheKey, &cached, billingPriceCacheTTL)
	return a.applyOffpeakIfNeeded(pr, raw)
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

// splitCostParts 一次用量按三档单价拆成三项金额 —— 这条算术全仓唯一实现
//
// 输入是**可能脏**的 token 三元组（回滚/校正流水、上游改字段都会给出负值）
// 与三档单价（元/百万 token）；输出三项金额及它们的合计，量纲是
// 「token × 元/百万 token」，调用方自己除 BillingTokensPerUnit 换成元。
//
// ## 钳负只在这里做（2026-12-07 审查 #2）
//
// 同一条「未命中×输入价 + 命中×缓存价 + 输出×输出价」原本有四份实现，
// 钳法已经分叉：其中两份先算 cached = min(prompt, max(0, cached))，另有一份
// 拿未钳的 cached 直接乘缓存价。prompt 为负时那份会算出**负的命中金额**，
// 于是三项之和小于流水总额，等比校准再把差额摊回三项 —— 用户看到的三个
// 分项全是错的。现在四份都调这里：
//
//	prompt < 0      按 0（负输入量不存在）
//	cached < 0      按 0
//	cached > prompt 钳到 prompt（命中不可能超过输入总量）
//	completion < 0  按 0（负输出不得变成负金额）
//
// 扣减侧（billing_tokens.go 的 SplitUsage）用的是同一套钳法 —— 一个数
// 算两份时，钳法不一致就等于两份数不一样。
func splitCostParts(t BillingTokens, inRate, hitRate, outRate float64) (miss, hit, out, sum float64) {
	prompt := maxInt(0, t.Prompt)
	cached := minInt(prompt, maxInt(0, t.Cached))
	output := maxInt(0, t.Completion)
	miss = float64(prompt-cached) * inRate
	hit = float64(cached) * hitRate
	out = float64(output) * outRate
	return miss, hit, out, miss + hit + out
}

// BillingCost 按 token 计价（输入不含命中缓存部分，缓存走 cached 单价）
//
// 算术与钳负见 splitCostParts；这里只把量纲换成元并保留 6 位小数
// （分以下的第三、四位），与流水表 amount 的精度一致。
func BillingCost(p *PriceRule, t BillingTokens) float64 {
	if p == nil {
		return 0
	}
	_, _, _, gross := splitCostParts(t, p.Input, p.Cached, p.Output)
	return roundTo(gross/float64(BillingTokensPerUnit), 6)
}
