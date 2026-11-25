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

// BillingSpendPartsTriple 一次查询同时算出「累计 / 今日 / 本月」三组分项金额
//
// 为什么要合并：原实现调用 BillingSpendParts 三次，每次都把 balance_logs
// 按 (source_id, model) 重新 GROUP BY 一遍。钱包页一次打开 = 3 次同样的聚合，
// 实测占钱包接口总耗时的一半以上。
//
// 合并方式：一条 SQL 用条件聚合同时取出三个时间段的 token，
// 分组仍按 (source_id, model)——每组拿到三套 token，再各自套费率算价。
// 分组数不变（本例 7 组），SQL 从 3 条降到 1 条，费率查询也从 21 次降到 7 次。
func (a *App) BillingSpendPartsTriple(uid int, todayStart, monthStart string, totals [3]float64) [3][3]float64 {
	sql := `SELECT source_id, model,
	               COALESCE(SUM(prompt_tokens), 0) p_all,
	               COALESCE(SUM(cached_tokens), 0) c_all,
	               COALESCE(SUM(completion_tokens), 0) o_all,
	               COALESCE(SUM(CASE WHEN created_at >= ? THEN prompt_tokens ELSE 0 END), 0) p_today,
	               COALESCE(SUM(CASE WHEN created_at >= ? THEN cached_tokens ELSE 0 END), 0) c_today,
	               COALESCE(SUM(CASE WHEN created_at >= ? THEN completion_tokens ELSE 0 END), 0) o_today,
	               COALESCE(SUM(CASE WHEN created_at >= ? THEN prompt_tokens ELSE 0 END), 0) p_month,
	               COALESCE(SUM(CASE WHEN created_at >= ? THEN cached_tokens ELSE 0 END), 0) c_month,
	               COALESCE(SUM(CASE WHEN created_at >= ? THEN completion_tokens ELSE 0 END), 0) o_month
	        FROM balance_logs WHERE user_id = ? AND type = 'consume'
	        GROUP BY source_id, model`
	rows, err := a.DB.Query(sql, todayStart, todayStart, todayStart, monthStart, monthStart, monthStart, uid)
	if err != nil {
		return [3][3]float64{}
	}

	var all, today, month [3]float64 // [未命中, 命中, 输出]
	for _, r := range rows {
		price := a.BillingPrice(intOf(r, "source_id"), strOf(r, "model"))
		if price == nil {
			continue
		}
		in := price.Input / float64(BillingTokensPerUnit)
		hitRate := price.Cached / float64(BillingTokensPerUnit)
		outRate := price.Output / float64(BillingTokensPerUnit)

		// 三套 (p, cached, o) 分别累加
		add := func(dst *[3]float64, p, cached, o int) {
			c := minInt(p, maxInt(0, cached))
			dst[0] += float64(maxInt(0, p-c)) * in
			dst[1] += float64(c) * hitRate
			dst[2] += float64(maxInt(0, o)) * outRate
		}
		add(&all, intOf(r, "p_all"), intOf(r, "c_all"), intOf(r, "o_all"))
		add(&today, intOf(r, "p_today"), intOf(r, "c_today"), intOf(r, "o_today"))
		add(&month, intOf(r, "p_month"), intOf(r, "c_month"), intOf(r, "o_month"))
	}

	// 等比校准：历史费率变更会让反算和 ≠ 流水总额，按总额缩放保证三项之和 = 总额
	scale := func(v [3]float64, total float64) [3]float64 {
		sum := v[0] + v[1] + v[2]
		if sum > 0 && total > 0 && math.Abs(sum-total) > 0.0000005 {
			k := total / sum
			return [3]float64{v[0] * k, v[1] * k, v[2] * k}
		}
		return v
	}
	return [3][3]float64{scale(all, totals[0]), scale(today, totals[1]), scale(month, totals[2])}
}
