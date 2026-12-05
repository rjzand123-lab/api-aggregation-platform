// 按量付费单价的查询与换算：回答「我不买包，用余额调这一档要多少钱」。
//
// 与 productquote.go 分开的理由是职责：那个文件管「token 单位怎么换算」
// （计费 token ↔ 原始 token），本文件管「钱从哪来」（读 price_rules）。
// 两者的失败面不同——前者算错是展示失真，后者算错是对比结论整个反过来。
package app

// PayAsYouGoUnitPrice 按量付费的等效单价（元 / 百万计费 token）
//
// 回答「我不买包、用余额调这一档，每百万计费 token 要花多少钱」。
//
// ## 必须用**挂牌价**，不能用成本价
//
// 曾经这里用一张写死的成本表反算，结果算出「买包比按量付费贵 39%」——
// 因为成本是平台自己的支出，而用户按量付费看到的是 price_rules 的挂牌价。
// 拿成本价冒充挂牌价，对比结论会整个反过来，而这条结论正是本页存在的理由。
//
// 所以这里读**该档位代表模型的挂牌费率**（price_rules 的 input/cached/output），
// 按 90% 命中率折算成「元/百万计费 token」——与用户实际被扣的算术同一套。
//
// ## 为什么取「最贵」而不是逐模型算
//
// 一个档位下可能挂多个模型、多个价（实测初级档从 0.8/0.23/2.8 到
// 2.0/0.04/8.0，差 2.3 倍）。逐模型算要输出一张矩阵，用户看不懂，
// 而商品页只需要回答「这一档大概多少钱」。取最贵的作为代表，方向安全：
// 对用户展示「按量付费要花这么多」，宁可高估他的成本。
func (a *App) PayAsYouGoUnitPrice(productTier, userTier int) float64 {
	if productTier < 0 || productTier > TierMax || a == nil {
		return 0
	}
	base := a.tierListUnitPrice(productTier)
	if base <= 0 {
		return 0
	}
	span := productTier - userTier
	if span < 0 {
		span = 0
	}
	if span >= len(crossTierFactors) {
		span = len(crossTierFactors) - 1
	}
	return roundTo(base*crossTierFactors[span], 3)
}

// tierListUnitPrice 某档位按量付费的等效挂牌单价（元/百万计费 token）
//
// 从 price_rules 读该档位启用源上挂的模型费率，取最贵的那个。
// 读不到（该档位没有启用源）返回 0，调用方据此不展示对比——
// 编一个数字出来比不显示更糟。
func (a *App) tierListUnitPrice(tier int) float64 {
	if a == nil || a.DB == nil {
		return 0
	}
	// 该档位启用源上挂着的模型名（models 是 JSON 数组）
	rows, err := a.DB.Query(
		"SELECT models FROM api_sources WHERE status = 1 AND tier = ?", tier)
	if err != nil {
		return 0
	}
	best := 0.0
	for _, row := range rows {
		for _, model := range jsonStrings(strOf(row, "models")) {
			// a.l1 可能为 nil（测试里手搓的 App、或还没初始化的实例）。
			// BillingPrice 内部直接 a.l1.get 会空指针，所以这里不走它，
			// 改调不依赖缓存的查询——报价是低频调用，不缓存也不慢。
			pr := a.priceRuleNoCache(0, model)
			if pr == nil {
				continue
			}
			if unit := unitFromPriceRule(pr.Input, pr.Cached, pr.Output); unit > best {
				best = unit
			}
		}
	}
	return best
}

// priceRuleNoCache 匹配费率但不碰 L1 缓存
//
// 与 BillingPrice 的差别只有两点：不读缓存、不写缓存。SQL 与排序完全照抄
// （含 score 的优先级：源级 > 全站级，具体模型 > 通配），否则报价会与
// 实际计费用到不同的规则——那是最难被发现的一类偏差。
//
// 为什么不复用 BillingPrice：它内部无条件 a.l1.get / a.l1.set，
// 而 l1 在「App 刚构造、还没 Init」时是 nil，直接空指针。
// 报价只在下单/列表时调用，频率低，不值得为它引入缓存依赖。
func (a *App) priceRuleNoCache(sourceID int, model string) *PriceRule {
	if a == nil || a.DB == nil {
		return nil
	}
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
	// 命中通配规则时用家族参考价覆盖——与 BillingPrice 同一处理，
	// 否则「没配具体模型价、走通配」的档位报价会变成 0
	if pr.Model == "*" {
		if fam := BillingFamilyPrice(model); fam != nil {
			pr.Input, pr.Output, pr.Cached = fam[0], fam[1], fam[2]
		}
	}
	// 配了谷价就取峰谷平均：报价页回答「这一档大概多少钱」，
	// 只按峰时算会把按量付费高估一倍，用户看到「买包省很多」的假象
	if v, ok := r["input_price_offpeak"]; ok && v != nil {
		pr.Input = (pr.Input + floatOf(r, "input_price_offpeak")) / 2
	}
	if v, ok := r["output_price_offpeak"]; ok && v != nil {
		pr.Output = (pr.Output + floatOf(r, "output_price_offpeak")) / 2
	}
	if v, ok := r["cached_price_offpeak"]; ok && v != nil {
		pr.Cached = (pr.Cached + floatOf(r, "cached_price_offpeak")) / 2
	}
	return pr
}
