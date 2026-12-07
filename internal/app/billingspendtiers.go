// 钱包「消费去向」：按源档位拆分消费金额，让用户看懂钱花在哪一档、有没有跨档加价。
//
// 为什么需要（2026-11-27）：跨档倍率上线后，用户看到的「今日消费」可能明显
// 高于自己按 token × 费率算出的原价（跨 2 档 ×1.6）。原钱包页只显示总额与
// 三项 token 拆分，完全没有「这多出来的钱是什么」的线索，用户只能怀疑算错账
// ——实测已有用户按原价估算后认为被多扣。本文件提供按档位聚合的数据，
// 前端在「消费统计」卡片下用几行文字说明去向。
//
// 与 BillingSpendParts 的分工：
//
//	BillingSpendParts  按「未命中/命中/输出」拆（回答「钱花在哪种 token 上」）
//	本文件            按「源档位/是否跨档」拆（回答「钱花在哪个档位、被加价多少」）
//
// 两者都从 balance_logs 聚合，都按流水总额等比校准，保证各自之和 = 总额。
//
// 关联：internal/app/billingspendparts.go（同构的 token 分项）、
// internal/app/crosstier.go（跨档倍率表，本文件只做展示不参与计价）、
// internal/httpsrv/userwallet.go（route=wallet 响应组装）。
package app

// SpendTierRow 一个档位分组下的消费汇总
type SpendTierRow struct {
	Tier      int     `json:"tier"`       // 源档位（已归一到 0..3，反代按 3）
	TierName  string  `json:"tier_name"`  // 档位展示名（初级/中级/高级/最高）
	Amount    float64 `json:"amount"`     // 该档消费金额（等比校准后）
	Base      float64 `json:"base"`       // 按当前费率算出的原价（未乘倍率）
	Factor    float64 `json:"factor"`     // 实际倍率 = Amount / Base（1.0 = 原价）
	Requests  int     `json:"requests"`   // 该档请求笔数
	CrossTier bool    `json:"cross_tier"` // 是否高于用户等级（跨档加价）
}

// SpendTiers 按源档位拆分消费，并标出跨档加价部分。
//
// since 为空串 = 累计；否则为 "2006-01-02 15:04:05" 起点。
// level 为**用户当前等级**：用它判断「这次调用是否跨档」，只影响 cross_tier
// 标记与文案，不影响任何金额（金额完全来自流水，倍率只是反算出来给人看）。
//
// 返回的 rows 按金额从大到小排序；crossExtra 是「跨档加价金额」合计，
// 即用户实际支付中超出原价的那部分（0 表示全部按原价结算）。
func (a *App) SpendTiers(uid, level int, since string) (rows []SpendTierRow, total, crossExtra float64) {
	if uid <= 0 {
		return nil, 0, 0
	}
	sql := `SELECT source_id, model,
	               COALESCE(SUM(-amount), 0) amt,
	               COUNT(*) n,
	               COALESCE(SUM(prompt_tokens), 0) p,
	               COALESCE(SUM(cached_tokens), 0) cached,
	               COALESCE(SUM(completion_tokens), 0) o
	        FROM balance_logs WHERE user_id = ? AND type = 'consume'`
	args := []any{uid}
	if since != "" {
		sql += " AND created_at >= ?"
		args = append(args, since)
	}
	sql += " GROUP BY source_id, model"

	recs, err := a.DB.Query(sql, args...)
	if err != nil {
		return nil, 0, 0
	}

	// 按档位聚合（key = 归一后的档位）
	//
	// 先把「源 ID → 档位」预建一张表：SourceByID 每次都线性遍历 SourcesEnabled()，
	// 放进分组循环里就是 O(分组数 × 源数)。分组数虽小（通常个位数），但钱包页
	// 一次要算「今日 + 本月」两遍，预建一次更稳妥。
	tierOf := make(map[int]int, len(a.SourcesEnabled()))
	for _, src := range a.SourcesEnabled() {
		tierOf[intOf(src, "id")] = TierEffective(intOf(src, "tier"))
	}

	agg := map[int]*SpendTierRow{}
	for _, r := range recs {
		srcID := intOf(r, "source_id")
		amt := floatOf(r, "amt")
		total += amt

		// 源已删除（source_id 查不到）时归到「未知档位」用 -1 表示，
		// 绝不能当作 tier=0（初级）——那会把无法归属的消费伪装成免费档，
		// 用户看到「初级档花了很多钱」反而更困惑。
		tier, known := tierOf[srcID]
		if !known {
			tier = -1
		}

		row, ok := agg[tier]
		if !ok {
			row = &SpendTierRow{Tier: tier, TierName: spendTierLabel(tier)}
			agg[tier] = row
		}
		row.Amount += amt
		row.Requests += intOf(r, "n")

		// 原价：用该源+模型的当前费率乘 token 反算（与 BillingSpendParts 同口径）。
		// 这是「估算值」——历史费率变过会对不上，所以倍率按「本档」口径校准（见下）。
		if price := a.BillingPrice(srcID, strOf(r, "model")); price != nil {
			// 算术与钳负走 splitCostParts（billing_part2.go 的唯一实现）：
			// 与钱包消费分项、与 BillingCost 必须是同一条式子，否则
			// 「三项之和 = 总额」「Base 与 Amount 同口径」这两条都保不住。
			_, _, _, sum := splitCostParts(
				BillingTokens{Prompt: intOf(r, "p"), Completion: intOf(r, "o"), Cached: intOf(r, "cached")},
				price.Input, price.Cached, price.Output)
			row.Base += sum / float64(BillingTokensPerUnit)
		}
	}

	// 校准口径：**每档各自按自己的流水额校准**，而不是全局等比缩放。
	//
	// 为什么不能全局缩放（实测踩过）：全局把各档 Base 按「总额/总Base」统一乘 k，
	// 会把真实倍率抹平——aaa 的真实数据是「高级档 ×1.6、初级档 ×1.0」，
	// 全局缩放后显示成 1.27 和 0.80，两个数字都不对，用户依然看不懂。
	//
	// 各档独立校准的语义是：每档 Base 都按「该档自己的原价口径」估算，
	// 再与该档真实流水额对齐，于是 Factor = 该档实际倍率，物理意义正确。
	//
	// 代价：各档 Base 之和不再等于总额（因为每档缩放系数不同）。这没关系——
	// Base 本来就是「估算原价」，而「各档金额之和 = 总额」是必须成立的，
	// 金额本身不做任何缩放（Amount 全部来自流水，分毫不改）。
	for _, row := range agg {
		// 倍率 = 实付 / 原价估算。Base<=0（该档全部源都没配价）时留 0，
		// 前端据此不显示倍率——没有基准就不该编一个数字出来。
		if row.Base > 0 {
			k := row.Amount / row.Base
			// 差得离谱（>10 倍）说明费率缺失或历史变更过大，倍率没有参考价值：
			// 清掉 Base 与 Factor，让前端只显示金额，不显示误导性的倍数。
			if k > 0 && k <= 10 {
				row.Factor = roundTo(k, 4)
			} else {
				row.Base, row.Factor = 0, 0
			}
		}
		// 跨档判定：档位高于用户等级即视为跨档（与 CrossTierFactor 同口径）。
		// 档位未知（-1）一律不算跨档——没有依据就不给用户加这个标记。
		row.CrossTier = row.Tier >= 0 && row.Tier > level
		if row.CrossTier && row.Base > 0 && row.Amount > row.Base {
			crossExtra += row.Amount - row.Base
		}
		rows = append(rows, *row)
	}

	sortSpendTiers(rows)
	return rows, total, roundTo(crossExtra, 6)
}

// spendTierLabel 档位展示名；未知档位给出可读文案
func spendTierLabel(tier int) string {
	if tier < 0 {
		return "未知档位"
	}
	return TierName(tier)
}

// sortSpendTiers 按金额从大到小排序（金额相同按档位升序，保证输出稳定）
func sortSpendTiers(rows []SpendTierRow) {
	for i := 1; i < len(rows); i++ {
		for j := i; j > 0; j-- {
			if rows[j].Amount > rows[j-1].Amount ||
				(rows[j].Amount == rows[j-1].Amount && rows[j].Tier < rows[j-1].Tier) {
				rows[j], rows[j-1] = rows[j-1], rows[j]
				continue
			}
			break
		}
	}
}
