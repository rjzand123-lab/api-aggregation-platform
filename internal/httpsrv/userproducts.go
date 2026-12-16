// 用户端商品接口（一）：单品报价组装（productQuote）。
//
// 为什么单独拆开（2026-12-11）：整个 products_public 接口的注释与实现
// 超过 240 行死线（本文件 257 行）。按职责拆成两份：
//
//	本文件        productQuote —— 单个商品的完整报价（含版本比价口径）
//	userproducts_public.go —— 路由适配、商品列表、换算依据下发
//
// 比价口径（谷价版为什么按全谷价比）是产品决策的正文，见
// productquote_compare.go 文件头的「谷价版的比价口径」。
//
// 为什么不返回后台备注（remark）：那是管理员写给自己的（比如「渠道A采购价」），
// 属于经营信息，不该出现在用户页面。
package httpsrv

import (
	"aiapigo/internal/app"
)

// productQuote 组装单个商品的完整报价（含可自证字段）
//
// ## 为什么单独一个函数
//
// 用户端的「对比」不是一句文案，而是一组必须能互相验证的数字：
//
//	pay_fen              这次你要付多少（按你的档位算过）
//	unit_price           折算单价（元/百万计费 token）
//	payg_unit_price      不买包、走按量付费的等效单价
//	save_percent         买包比按量付费省百分之几
//	raw_token_estimate   额度（原始 token）。2026-12-06 口径重定后
//	                     token_limit 本身就是原始 token，故等于 token_limit，
//	                     保留字段只为不破坏前端契约（旧版曾乘换算倍数，
//	                     新口径下那样会重复放大 6.14 倍）
//
// 任何一项算错，用户拿去问 AI 一验就露馅，比不给更糟。
// 所以这些数全部由后端算，前端只负责展示（见 app/productquote.go）。
func (s *Server) productQuote(uid int, p app.Product, payFen int, channel, billing string) map[string]any {
	unit := app.ProductUnitPrice(payFen, p.TokenLimit)
	// 按量付费单价只对带档位的商品有意义：topup 没有档位概念
	paygUnit := 0.0
	savePct := 0
	userTier := s.App.ProductUserTier(uid)
	if p.Kind != app.ProductKindTopup && p.TierMask != 0 {
		productTier := app.SingleTierOf(p.TierMask)
		paygUnit = s.App.PayAsYouGoUnitPrice(productTier, userTier)
		if paygUnit > 0 && unit > 0 {
			savePct = int((1 - unit/paygUnit) * 100)
		}
	}
	out := map[string]any{
		"id":              p.ID,
		"name":            p.Name,
		"kind":            p.Kind,
		"channel":         channel,
		"billing":         billing,
		"price_fen":       p.PriceFen,
		"pay_fen":         payFen,
		"stock":           p.Stock,
		"sold":            p.Sold,
		"expire_days":     p.ExpireDays,
		"tier_mask":       p.TierMask,
		"token_limit":     p.TokenLimit,
		"unit_price":      unit,
		"payg_unit_price": paygUnit,
		"save_percent":    savePct,
		// 2026-12-06：口径重定后 token_limit 就是原始 token（见 productquote.go
		// 的 PlanBaseUnit 推导），不再乘换算倍数。旧写法会重复放大 6.14 倍，
		// 让用户看到「约合 4 亿 token」而实际只有 6588 万。
		"raw_token_estimate": p.TokenLimit,
		// 2026-12-09 用户端校验审查 #49：**不再下发 p.Remark**。
		// 备注是管理员写给自己看的经营信息（渠道类型、采购价、包倍率），
		// 文件头第 7-8 行早就写明「不返回后台备注」，实现却原样下发了。
		//
		// 但 remark 不能简单删掉：已上线的前端仍读它判断版本（
		// user-shop-quota.js 的 isBalanced 用 /峰谷各半版/ 匹配 remark，
		// user-shop-card.js 拿 remark 当卡片说明）。所以下发的是
		// **只有版本标记本身**的字段（app.PlanVersionMark），
		// 渠道/倍率这类内部信息不再出库；版本标签照常显示。
		"remark": app.PlanVersionMark(&p),
		// 新字段：版本标记（"50"=均衡版 / "100"=全峰版 / "0"=谷价版），
		// 供前端改用结构化字段判断，不必再对 remark 做子串匹配。
		"plan_version": app.PlanVersionOf(&p),
		"sold_out":     p.Stock <= 0,
	}
	// 充值加送（2026-12-16）：只对充值类商品下发，且比例 > 0 才带这两个键。
	// 卡片按「充 X 到 Y」展示；比例是后端口径，前端不自己乘。
	if p.Kind == app.ProductKindTopup {
		if pct := s.App.TopupBonusPercent(); pct > 0 {
			out["bonus_percent"] = pct
			out["bonus_fen"] = int(float64(payFen) * pct / 100)
		}
	}
	// 对比弹窗的原始三项费率（2026-12-11）。只对有档位的额度包下发；
	// 读不到该档位价格时不下发 compare，前端显示「暂无法对比」，不编价。
	if p.Kind == app.ProductKindQuota && p.TierMask != 0 {
		productTier := app.SingleTierOf(p.TierMask)
		if payg, ok := s.App.PaygComparePriceSet(productTier, userTier); ok {
			// 卡片上的「比按量省」与弹窗默认假设必须同源：97% 命中、
			// 0.5% 输出；峰谷口径按**包的版本**取（全峰 / 峰谷各半 / 全谷价），
			// 不再只有两态。旧值用 92% 标定结构 + 真实峰谷占比，和弹窗各说
			// 一套，用户会以为数字被改过。
			version := app.PlanVersionOf(&p)
			// 2026-12-16：做包画像改为 95% 命中 / 4.4% 未命中 / 0.6% 输出，
			// 对比默认占比必须同源，否则卡片「省多少」与说明卡口径打架。
			paygUnit = payg.UnitAt(0.95, 0.006, version) // CrossFactor=1，同档标准价
			if paygUnit > 0 && unit > 0 {
				savePct = int((1 - unit/paygUnit) * 100)
			}
			out["payg_unit_price"] = paygUnit
			out["save_percent"] = savePct
			// 低等级买家跨档时的真实按量价另存，弹窗单独展示；不混入
			// 「套餐 > 同档按量 > 官方」的主比较。
			yourPayg := payg
			yourPayg.CrossFactor = payg.YourCrossFactor
			yourUnit := yourPayg.UnitAt(0.95, 0.006, version)
			out["your_payg_unit_price"] = yourUnit
			// ## 谷价版为什么按「全谷价」比价而不是「峰谷各半」
			//
			// 对比的双方是「买谷价版」与「不买包、同样用法走按量」。
			// 同一种用法下，买包侧额度按谷价标定（= 全峰版 2 倍），按量侧
			// 在谷时本来就按谷价计费——两边同一套谷价，「省多少」才是真的。
			// 若拿峰谷各半去比，按量侧被峰价拉高，算出来的省 x% 也虚高。
			// 完整推导见 productquote_compare.go 文件头的「谷价版比价口径」。
			out["payg_basis"] = "95%命中 / 4.4%未命中 / 0.6%输出；" + map[string]string{
				"0": "全谷价", "50": "峰谷各半", "100": "全峰价",
			}[version]
			out["compare"] = map[string]any{
				"payg":          payg,
				"official":      app.OfficialComparePriceSet(),
				"version":       version,
				"fx":            app.OfficialCNYPerUSD,
				"default_hit":   0.95,
				"default_out":   0.006,
				"max_out":       0.006,
				"calibrate_hit": app.PlanEstimateCacheHit(),
				"calibrate_out": app.PlanEstimateOutputRatio(),
			}
		}
	}
	// 分项额度（2026-12-06）：产品规则总纲 4.1 硬性要求「每个包必须分项
	// 列示额度，不得混成一个综合 token 数字」。
	//
	// 为什么三项在**后端**判空、而不是前端看 token_limit：分项商品的
	// token_limit 是三项之和的镜像（见 app/product_parts.go），历史商品
	// 也有值，两个字段无法区分。判据只能是与发货同一处的 Product.HasParts——
	// 若这里另写一套判据，会出现「页面显示分项、发出去的包按旧口径扣减」。
	//
	// 为什么历史商品**不下发这三个键**（而不是下发 0）：前端据「有没有
	// 这三个键」区分两种商品；下发 0 会让历史商品渲染出「三项各 0」的
	// 空分项区，比不显示更糟。省略键也让旧前端（缓存里没更新的 JS）
	// 完全不受影响——它本来就不读这些键。
	if p.HasParts() {
		out["tokens_hit"] = p.TokensHit
		out["tokens_miss"] = p.TokensMiss
		out["tokens_out"] = p.TokensOut
	}
	return out
}
