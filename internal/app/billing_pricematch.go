// 费率行的匹配：精确模型名优先、canon 归并兜底（2026-12-06 从 billing_part2.go 拆出）。
//
// ## 为什么要拆
//
// billing_part2.go 加了这套两轮匹配后到 266 行，超 240 死线。按职责拆：
// 本文件回答「用哪一行」，那边回答「用这行怎么算钱」。
package app

import "strings"

// PriceRuleCanonShadowed 这条规则的模型名是否被 canon 归并「遮住」
//
// ## 它回答什么（2026-12-06）
//
// BillingModelCanonical 会把一批 DeepSeek 别名归并到 deepseek-flash /
// deepseek-v4-pro。被归并的行有一个微妙性质：
//
//	请求的模型名**正好等于**这一行的 model  → 命中本行（精确名优先）
//	请求的模型名是别的别名，归并到同一个 canon → 命中的是 canon 那一行
//
// 所以「被遮住」不等于「不可达」——修复前才是不可达（旧实现只查 canon
// 键，被归并的行永远选不中）。修复后它仍会在「按原始名请求」时生效。
//
// 实测 enabled=1 的 32 条规则里有 11 条属于被遮住；它们的价格目前与
// canon 行相同，所以行为无差异，但**只改其中一行不会影响其它别名**——
// 这正是修复前做不到的事。
//
// 返回 true 只用于后台展示提示（「本行仅对同名的精确请求生效」），
// 不参与任何计价判断。
func PriceRuleCanonShadowed(model string) bool {
	raw := strings.TrimSpace(model)
	if raw == "" || raw == "*" {
		return false
	}
	return BillingModelCanonical(raw) != raw
}

// 费率查询 SQL：两条**编译期常量**，不再运行时做占位替换。
//
// 历史：曾用模板 + sprintfSQL(strings.Replace) 每次调用复制整条 SQL，
// 且函数名叫 sprintf 却并不做格式化，误导读者以为这里在做 fmt 拼接。
// 现在直接拆成 head/tail 常量拼出「精确匹配」与「带 '*' 通配兜底」两条，
// SQL 文本在编译期确定，无任何外部输入参与拼接（与旧实现逐字节一致）。
const priceRuleSQLHead = `SELECT model, input_price, output_price, cached_price,
        input_price_offpeak, output_price_offpeak, cached_price_offpeak,
        (CASE WHEN source_id IS NOT NULL THEN 1 ELSE 0 END) + (CASE WHEN model <> '*' THEN 2 ELSE 0 END) AS score
 FROM price_rules
 WHERE enabled = 1 AND (source_id = ? OR source_id IS NULL) AND (model = ?`
const priceRuleSQLTail = `)
 ORDER BY score DESC, id ASC LIMIT 1`

// priceRuleSQLExact 精确模型名匹配（不含 '*'）
const priceRuleSQLExact = priceRuleSQLHead + priceRuleSQLTail

// priceRuleSQLWildcard 精确名 + '*' 通配兜底（canon 归并第二轮）
const priceRuleSQLWildcard = priceRuleSQLHead + ` OR model = '*'` + priceRuleSQLTail

// resolvePriceRuleRow 匹配一条费率行：**精确模型名优先，canon 归并兜底**
//
// ## 为什么顺序是「精确名先」（2026-12-06）
//
// 旧实现只有一轮：先把模型名 canon 归并，再用归并后的键查库。副作用是
// 「按原始名单独配的费率行永远选不中」——deepseek-v4-flash（WorkBuddy，
// tier3，占实测收入 92%）就单独配了一行却从未生效，只改它会毫无效果。
//
// 新实现两轮：
//
//	① 用**原始模型名**精确匹配（不含 '*'）——管理员为该模型单独配的行优先
//	② 用 canon 归并后的名字匹配，并允许 '*' 通配兜底
//
// 这样既让那 11 条规则重新生效，又完全保留「别名共用一份价」的能力：
// 只要没人按原始名单独配行，第二轮的结果与旧实现逐字节相同。
func (a *App) resolvePriceRuleRow(sourceID int, model string) map[string]any {
	raw := strings.TrimSpace(model)
	if raw == "" || a == nil || a.DB == nil {
		return nil
	}
	// ① 精确名优先（不允许通配混进来：否则 '*' 会抢在 canon 前面）
	if rows, err := a.DB.Query(priceRuleSQLExact, sourceID, raw); err == nil && len(rows) > 0 {
		return rows[0]
	}
	// ② canon 归并 + '*' 兜底（与旧实现完全一致）
	if rows, err := a.DB.Query(priceRuleSQLWildcard, sourceID, BillingModelCanonical(raw)); err == nil && len(rows) > 0 {
		return rows[0]
	}
	return nil
}

// priceRuleFromRow 把一行 SQL 结果转成 PriceRule（含峰谷与家族兜底）
func priceRuleFromRow(row map[string]any, model string) *PriceRule {
	if row == nil {
		return nil
	}
	pr := &PriceRule{
		Model:  strOf(row, "model"),
		Input:  floatOf(row, "input_price"),
		Output: floatOf(row, "output_price"),
		Cached: floatOf(row, "cached_price"),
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
	if v, ok := row["input_price_offpeak"]; ok && v != nil {
		pr.OffpeakInput = floatOf(row, "input_price_offpeak")
		pr.HasOffpeak = true
	}
	if v, ok := row["output_price_offpeak"]; ok && v != nil {
		pr.OffpeakOutput = floatOf(row, "output_price_offpeak")
		pr.HasOffpeak = true
	}
	if v, ok := row["cached_price_offpeak"]; ok && v != nil {
		pr.OffpeakCached = floatOf(row, "cached_price_offpeak")
		pr.HasOffpeak = true
	}
	return pr
}
