// 钱包消费分项反算：balance_logs 只存每笔总额，未存「未命中缓存/命中缓存/输出」拆分。
//
// 对应 PHP common/billing-helpers.php 的 billing_spend_parts()：
// 按 (source_id, model) 分组后用 price_rules 现价反算，历史费率变更会使
// 反算和 ≠ 流水总额，故按流水总额等比校准，保证三项之和 = 总额。
//
// 关联：internal/httpsrv/userwallet.go（route=wallet 消费统计表）、
// internal/app/billing.go（BillingPrice 费率匹配、BillingTokensPerUnit 单价分母）。
package app

import "math"

// BillingSpendParts 返回 [未命中缓存, 命中缓存, 输出] 三项金额（元）。
//
// since 为空串 = 累计（不分时间段）；否则为 "2006-01-02 15:04:05" 起点，
// 与 PHP 侧传 date('Y-m-d 00:00:00') / date('Y-m-01 00:00:00') 等价。
// total 为该时间段的消费流水总额，用于等比校准。
func (a *App) BillingSpendParts(uid int, since string, total float64) [3]float64 {
	sql := `SELECT source_id, model,
	               COALESCE(SUM(prompt_tokens), 0) p,
	               COALESCE(SUM(cached_tokens), 0) cached,
	               COALESCE(SUM(completion_tokens), 0) c
	        FROM balance_logs WHERE user_id = ? AND type = 'consume'`
	args := []any{uid}
	if since != "" {
		sql += " AND created_at >= ?"
		args = append(args, since)
	}
	sql += " GROUP BY source_id, model"

	rows, err := a.DB.Query(sql, args...)
	if err != nil {
		return [3]float64{}
	}

	var unc, hit, out float64
	for _, r := range rows {
		// source_id 为 NULL 表示全站规则；intOf 对 nil 返回 0，与 PHP (int)null 一致
		price := a.BillingPrice(intOf(r, "source_id"), strOf(r, "model"))
		if price == nil {
			continue // 该源+模型未配价 → 不计费，无需拆分
		}
		p := intOf(r, "p")
		cached := minInt(p, maxInt(0, intOf(r, "cached")))
		c := intOf(r, "c")
		unc += float64(maxInt(0, p-cached)) * price.Input / float64(BillingTokensPerUnit)
		hit += float64(cached) * price.Cached / float64(BillingTokensPerUnit)
		out += float64(c) * price.Output / float64(BillingTokensPerUnit)
	}

	sum := unc + hit + out
	if sum > 0 && total > 0 && math.Abs(sum-total) > 0.0000005 {
		k := total / sum
		unc *= k
		hit *= k
		out *= k
	}
	return [3]float64{unc, hit, out}
}
