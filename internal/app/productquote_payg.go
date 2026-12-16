// 按量付费单价的查询与换算：回答「我不买包，用余额调这一档要多少钱」。
//
// 与 productquote.go 分开的理由是职责：那个文件管「token 单位怎么换算」
// （计费 token ↔ 原始 token），本文件管「钱从哪来」（读 price_rules）。
// 两者的失败面不同——前者算错是展示失真，后者算错是对比结论整个反过来。
package app

import "strings"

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
// 所以这里读**该档位 DeepSeek 同族代表模型的挂牌费率**，按估算命中率
// 折算成「元/百万计费 token」——与用户实际被扣的算术同一套。
//
// ## 为什么只取 DeepSeek 同族
//
// 一个档位下可能挂多个品牌。GLM 等模型与 DeepSeek 官方刊例价不是同一
// 商品，直接比较会得出错误的「我们比官方贵/便宜」。若同族有多个别名，
// 取峰价折算后最高的一条，避免低估按量支出；一个同族规则都没有时返回 0，
// 前端不显示对比，不拿别的品牌凑数。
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
	// 2026-12-16：按量实扣 = 挂牌价 × 档位百分比。展示的按量单价必须同源，
	// 否则卡片上「比按量省 X%」会按未打折的挂牌价算，用户看到的省幅偏小。
	pct := a.PaygTierPct(productTier)
	if pct <= 0 || pct > 1 {
		pct = 1
	}
	return roundTo(base*crossTierFactors[span]*pct, 3)
}

// tierListUnitPrice 某档位按量付费的等效挂牌单价（元/百万计费 token）
//
// 从 price_rules 读该档位启用源上挂的模型费率，取最贵的那个。
// 读不到（该档位没有启用源）返回 0，调用方据此不展示对比——
// 编一个数字出来比不显示更糟。
func (a *App) tierListUnitPrice(tier int) float64 {
	pr := a.tierPeakRule(tier)
	if pr == nil {
		return 0
	}
	// priceRuleNoCache 已按真实峰谷占比把 Input/Cached/Output 混合好；
	// 这里取混合后的值，Peak* 字段仍保留给「全峰 / 峰谷各半」对比。
	return unitFromPriceRule(pr.Input, pr.Cached, pr.Output)
}

// priceRuleNoCache 匹配费率但不碰 L1 缓存
//
// 与 BillingPrice 的差别只有两点：不读缓存、不写缓存。**匹配顺序完全复用
// resolvePriceRuleRow**（精确名优先、canon 兜底），否则报价会与实际计费
// 用到不同的规则——那是最难被发现的一类偏差。
//
// 为什么不复用 BillingPrice：它内部无条件 a.l1.get / a.l1.set，
// 而 l1 在「App 刚构造、还没 Init」时是 nil，直接空指针。
// 报价只在下单/列表时调用，频率低，不值得为它引入缓存依赖。
func (a *App) priceRuleNoCache(sourceID int, model string) *PriceRule {
	if a == nil || a.DB == nil {
		return nil
	}
	pr := priceRuleFromRow(a.resolvePriceRuleRow(sourceID, model), model)
	if pr == nil {
		return nil
	}
	// 配了谷价就取峰谷加权：报价页回答「这一档大概多少钱」，
	// 只按峰时算会把按量付费高估一倍，用户看到「买包省很多」的假象。
	//
	// 2026-12-06：权重由 planPeakShare() 给出（真实峰时占比），
	// 不再是「各取一半」——后者把峰时占比当成 50%，实测只有 20.8%。
	if pr.HasOffpeak {
		w := a.peakShare()
		pr.Input = blendPeakOffpeak(pr.PeakInput, pr.OffpeakInput, w)
		pr.Output = blendPeakOffpeak(pr.PeakOutput, pr.OffpeakOutput, w)
		pr.Cached = blendPeakOffpeak(pr.PeakCached, pr.OffpeakCached, w)
	}
	return pr
}

// tierPeakUnitPrice 某档位的**峰价**按量单价（元/百万计费 token）
//
// ## 为什么需要它（2026-12-07）
//
// tierListUnitPrice 返回的是峰谷加权价（峰时约 20.8%）。用它做「包是否
// 比按量便宜」的判断基准是错的：包覆盖**全时段**，用户在高峰期跑也算
// 在包里，所以对比必须拿最贵时段的价格。
//
// 实测差异：某档位加权价 0.655，峰价 0.931——用加权价判断会把一批
// 实际上很划算的包判成「比按量贵」。
//
// 取该档位每个模型峰价的计费单价，取最高（与 tierListUnitPrice 的
// 「取最贵」一致：最贵的那个决定用户会不会觉得亏）。
func (a *App) tierPeakUnitPrice(tier int) float64 {
	pr := a.tierPeakRule(tier)
	if pr == nil {
		return 0
	}
	return unitFromPriceRule(pr.PeakInput, pr.PeakCached, pr.PeakOutput)
}

// tierPeakRule 返回该档位按峰价折算后最贵的模型规则。
//
// 2026-12-11 从 tierPeakUnitPrice 抽出：对比弹窗需要三项原始费率，
// 不能只要一个加权单价。选取规则保持不变，二者必须共用同一个候选，
// 否则「卡片上的按量价」和「弹窗里的三项价格」会来自不同模型。
func (a *App) tierPeakRule(tier int) *PriceRule {
	if a == nil || a.DB == nil {
		return nil
	}
	rows, err := a.DB.Query(
		"SELECT models FROM api_sources WHERE status = 1 AND tier = ?", tier)
	if err != nil {
		return nil
	}
	best := 0.0
	var bestRule *PriceRule
	for _, row := range rows {
		for _, model := range jsonStrings(strOf(row, "models")) {
			// 只取 DeepSeek 同族。其它品牌（如 GLM）的价格不能直接与
			// DeepSeek 官方刊例价比较；混进来取「最贵」会让对比失去
			// 「同模型、同结构」的前提。
			if !strings.Contains(strings.ToLower(model), "deepseek") {
				continue
			}
			pr := a.priceRuleNoCache(0, model)
			if pr == nil {
				continue
			}
			peakIn, peakCache, peakOut := pr.PeakInput, pr.PeakCached, pr.PeakOutput
			if !pr.HasOffpeak {
				// 未配谷价的规则，Peak* 可能未填充；此时 Input 等就是全天价。
				peakIn, peakCache, peakOut = pr.Input, pr.Cached, pr.Output
			}
			if unit := unitFromPriceRule(peakIn, peakCache, peakOut); unit > best {
				best = unit
				bestRule = pr
			}
		}
	}
	return bestRule
}
