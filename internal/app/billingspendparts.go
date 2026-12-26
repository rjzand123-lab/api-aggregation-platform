// 钱包消费分项反算：流水的「未命中/命中/输出」拆分。
// 按 (source_id, model) 分组后用现价反算，历史费率变更会使反算和 ≠ 流水总额，故按流水总额等比校准。
// 关联：httpsrv/userwallet.go（消费统计表）、billing.go（BillingPrice/BillingTokensPerUnit）。
package app

import "math"

// BillingSpendPartsTriple 一次查询同时算出「累计 / 今日 / 本月」三组分项金额。
// 一条 SQL 用条件聚合同时取三个时间段的 token，分组仍按 (source_id, model)，再各自套费率算价。
func (a *App) BillingSpendPartsTriple(uid int, todayStart, monthStart string, totals [3]float64) [3][3]float64 {
	// 阶段 6：读来源切到 balance_logs_v2（存在且 v2 开启时）；v2 金额列为 µ 元、
	// token 列同名，聚合口径一致——这里不取金额（分项按 token 反算），SQL 相同。
	table := a.readBalanceLogsSource()
	if table == "balance_logs_v2" {
		return a.billingSpendPartsTripleV2(uid, todayStart, monthStart, totals)
	}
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
		// 三套 (p, cached, o) 分别累加。
		//
		// 拆分与钳负一律走 splitCostParts（billing_part2.go 的唯一实现）：
		// 这里原来自带一份钳法，prompt 为负时会算出负的命中金额，三项之和
		// 小于流水总额，随后的等比校准把差额摊回三项 —— 三个分项全错。
		add := func(dst *[3]float64, p, cached, o int) {
			miss, hit, out, _ := splitCostParts(
				BillingTokens{Prompt: p, Completion: o, Cached: cached},
				price.Input, price.Cached, price.Output)
			dst[0] += miss / float64(BillingTokensPerUnit)
			dst[1] += hit / float64(BillingTokensPerUnit)
			dst[2] += out / float64(BillingTokensPerUnit)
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

// billingSpendPartsTripleV2 balance_logs_v2 版（token 列同名；金额不在此查）。
func (a *App) billingSpendPartsTripleV2(uid int, todayStart, monthStart string, totals [3]float64) [3][3]float64 {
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
	        FROM balance_logs_v2 WHERE user_id = ? AND type = 'consume'
	        GROUP BY source_id, model`
	rows, err := a.DB.Query(sql, todayStart, todayStart, todayStart, monthStart, monthStart, monthStart, uid)
	if err != nil {
		return [3][3]float64{}
	}
	var all, today, month [3]float64
	for _, r := range rows {
		price := a.BillingPrice(intOf(r, "source_id"), strOf(r, "model"))
		if price == nil {
			continue
		}
		add := func(dst *[3]float64, p, cached, o int) {
			miss, hit, out, _ := splitCostParts(
				BillingTokens{Prompt: p, Completion: o, Cached: cached},
				price.Input, price.Cached, price.Output)
			dst[0] += miss / float64(BillingTokensPerUnit)
			dst[1] += hit / float64(BillingTokensPerUnit)
			dst[2] += out / float64(BillingTokensPerUnit)
		}
		add(&all, intOf(r, "p_all"), intOf(r, "c_all"), intOf(r, "o_all"))
		add(&today, intOf(r, "p_today"), intOf(r, "c_today"), intOf(r, "o_today"))
		add(&month, intOf(r, "p_month"), intOf(r, "c_month"), intOf(r, "o_month"))
	}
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
