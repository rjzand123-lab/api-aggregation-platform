// 用户端「模型价格」：按登录用户等级算出实际单价（2026-11-27）。
// 豁免：208 行（200 目标线之上，240 死线之下）。原因：userModelPrices / scalePrice / modelTiers 共同产出同一个只读响应（按登录用户等级算出实际单价），scalePrice 与 modelTiers 各只被 userModelPrices 调用，拆出去只会得到两个无独立调用者的壳文件。
// 已确认：无重复代码（check-duplicates.sh 已跑，本文件无真重复函数）、职责单一、无法按子流程继续拆。
//
// 需求原话：「移除文档中心的模型定价，然后模型定价在用户后台登录之后
// 显示根据其账号等级显示。显示的定价是启用了的模型，记住是模型」。
//
// ## 与文档中心公开价格表的区别
//
// 公开价是「原价」，用户实际付的价还要乘跨档倍率（见 app/crosstier.go）：
//
//	最终价 = 原价 × 跨档倍率
//	跨 0 档 ×1.0 / 跨 1 档 ×1.3 / 跨 2 档 ×1.6 / 跨 3 档 ×2.0
//
// 把原价摆在用户面前、让他自己乘，是最容易被投诉成「乱收费」的做法。
// 所以这个接口直接给出**他这一档实际要付的钱**，并同时回传原价与倍率，
// 让界面能解释「为什么这个数是这个数」。
//
// ## 「只显示启用了的模型」
//
// 取**交集**（用户明确要求）：
//
//	① 费率表里 enabled=1 的模型（管理员逐条开过的定价）
//	② 启用源里实际勾选了的模型（真的能调到的）
//
// 单看 ① 会把「配了价但源已下架」的模型列出来，用户照着查却调不通；
// 单看 ② 会把「能调但没配价」的模型列出来，而没配价意味着不计费，
// 列出来反而让人以为免费。交集才是「既在售、又定了价」的清单。
//
// 安全：只读接口，需登录；返回的全是价格与模型名，不含任何密钥或源凭据。
package httpsrv

import (
	"net/http"

	"aiapigo/internal/app"
)

// userModelPrices 模型价格（用户端，按登录用户等级计算实际单价）
//
// route: model_prices
//
// 返回：
//
//	{
//	  level, level_name,        当前用户等级
//	  factors: [{span, factor, label}],  跨档倍率表（前端据此解释加价）
//	  peak_now: bool,           当前是否高峰时段
//	  items: [{
//	    model, tier, tier_name, span, factor,
//	    peak: {input, cached, output},  高峰实际单价（已乘倍率）
//	    offpeak: {input, cached, output} | null, 空闲实际单价（未配谷价则 null）
//	    base: {input, cached, output},  原价（未乘倍率，供界面展示「原价 ×倍率」）
//	    has_offpeak: bool
//	  }]
//	}
func (s *Server) userModelPrices(w http.ResponseWriter, r *http.Request, user map[string]any) {
	// 基准档位 = 该用户密钥的生效档位（0..3），**不是 users.level**（只有 0/1）。
	//
	// 2026-12-05：计费侧已改成 app.ClientTierLevel（密钥档位），本页若还用
	// users.level 算倍率，用户会看到「页面说 ×1.0、账单却是 ×2.0」——
	// 这正是这个接口存在的意义所反对的事（见文件头：把原价摆在用户面前
	// 让他自己乘，是最容易被投诉成乱收费的做法）。
	//
	// 复用钱包页的 walletUserLevel：两处展示口径必须同源，
	// 否则同一个用户在钱包页和价格页会看到两套倍率。
	uid := appInt(user, "id")
	level := s.walletUserLevel(uid)
	if level < 0 {
		level = 0
	}

	// ① 可调用模型集合：启用源实际勾选的模型（与管理端公共模型清单同口径）
	//    同时记下该模型出现在哪些档位的源上——档位决定跨档倍率。
	tierOf := s.modelTiers()
	enabledModels := map[string]bool{}
	for m := range tierOf {
		enabledModels[m] = true
	}

	// ② 费率表：只取启用的、针对具体模型的全局规则（source_id IS NULL、model <> '*'）
	//
	// 为什么不取通配规则：通配是「没单独配价时的兜底」，它的价格是家族参考价，
	// 列在「模型价格」里会让人误以为每个模型都单独定过价。
	rows, err := s.App.DB.Query(
		`SELECT model, input_price, output_price, cached_price,
		        input_price_offpeak, output_price_offpeak, cached_price_offpeak
		   FROM price_rules
		  WHERE enabled = 1 AND source_id IS NULL AND model <> '*'
		  ORDER BY model ASC`)
	if err != nil {
		apiErr(w, "查询失败", 500)
		return
	}

	items := make([]map[string]any, 0, len(rows))
	for _, row := range rows {
		model := strOf(row, "model")
		// 交集：费率启用了、且该模型确实存在于启用源里
		if !enabledModels[model] {
			continue
		}
		tier := tierOf[model]
		// 跨档倍率按「该模型所在源的档位」算：同名模型若跨多个档位，
		// 取最高档（最贵的那个）——用户看到的价格宁可偏高不可偏低，
		// 否则实际扣费比页面贵就成了「误导性定价」。
		factor := app.CrossTierFactor(level, tier)
		span := app.TierEffective(tier) - level
		if span < 0 {
			span = 0
		}

		basePeak := map[string]any{
			"input":  floatOfAny(row["input_price"]),
			"cached": floatOfAny(row["cached_price"]),
			"output": floatOfAny(row["output_price"]),
		}
		peak := scalePrice(basePeak, factor)

		// 谷价：三列任一非 NULL 即视为配了峰谷
		hasOffpeak := false
		baseOff := map[string]any{"input": nil, "cached": nil, "output": nil}
		for _, pair := range [][2]string{
			{"input", "input_price_offpeak"},
			{"cached", "cached_price_offpeak"},
			{"output", "output_price_offpeak"},
		} {
			if v, ok := row[pair[1]]; ok && v != nil {
				baseOff[pair[0]] = floatOfAny(v)
				hasOffpeak = true
			}
		}

		item := map[string]any{
			"model":       model,
			"tier":        tier,
			"tier_name":   app.TierName(tier),
			"span":        span,
			"factor":      factor,
			"base":        basePeak,
			"peak":        peak,
			"has_offpeak": hasOffpeak,
		}
		if hasOffpeak {
			item["offpeak"] = scalePrice(baseOff, factor)
		} else {
			item["offpeak"] = nil
		}
		items = append(items, item)
	}

	apiOK(w, map[string]any{
		"level":      level,
		"level_name": app.LevelName(level),
		"factors":    app.CrossTierFactorTable(),
		"items":      items,
		"unit":       "元/每百万token",
	})
}

// scalePrice 把一组单价乘以倍率（nil 值原样保持 nil）
//
// 单独抽出来是因为峰价与谷价要用同一套规则缩放，内联两份容易漏掉某一项
// （只乘 input 忘了 output，是定价页最典型的错）。
func scalePrice(p map[string]any, factor float64) map[string]any {
	out := map[string]any{}
	for _, k := range []string{"input", "cached", "output"} {
		v, ok := p[k]
		if !ok || v == nil {
			out[k] = nil
			continue
		}
		out[k] = v.(float64) * factor
	}
	return out
}

// modelTiers 模型 → 档位（取该模型所在启用源的**最高**档位）
//
// 为什么要取最高：同名模型可能同时挂在初级源与最高档源上（family 模式）。
// 用户实际会被路由到哪一档取决于额度与优先级，无法在列表页确定；
// 此时按最高档展示价格，保证「页面价 ≥ 实付价」，不会出现
// 「页面写便宜、实际扣得贵」的误导。
func (s *Server) modelTiers() map[string]int {
	out := map[string]int{}
	rows, err := s.App.DB.Query(
		`SELECT tier, models FROM api_sources WHERE status = 1`)
	if err != nil {
		return out
	}
	for _, row := range rows {
		tier := intOfAny(row, "tier")
		for _, raw := range app.JSONStrings(strOf(row, "models")) {
			m := app.BillingModelCanonical(raw)
			if m == "" || m == "*" {
				continue
			}
			// 取最高档：TierEffective 把反代渠道(4)归一到 3，
			// 保证「反代=最高」在这里也成立。
			cur, seen := out[m]
			eff := app.TierEffective(tier)
			if !seen || eff > app.TierEffective(cur) {
				out[m] = tier
			}
		}
	}
	return out
}
