// 用户端商品接口：products_public（可购买的商品列表）。
//
// 为什么单独一个文件而不是并进 userpay.go：那个文件是「下单与查单」，
// 要跟外部支付平台交互；本文件只读一张本地表，没有外部依赖，
// 失败面完全不同（前者怕平台抖动，后者怕读库失败）。
//
// 为什么不返回后台备注（remark）：那是管理员写给自己的（比如「渠道A采购价」），
// 属于经营信息，不该出现在用户页面。
package httpsrv

import (
	"aiapigo/internal/app"
	"net/http"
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
		// 新字段：版本标记（"50"=均衡版 / "100"=全峰版），供前端改用
		// 结构化字段判断，不必再对 remark 做子串匹配。
		"plan_version": app.PlanVersionOf(&p),
		"sold_out":     p.Stock <= 0,
	}
	// 对比弹窗的原始三项费率（2026-12-11）。只对有档位的额度包下发；
	// 读不到该档位价格时不下发 compare，前端显示「暂无法对比」，不编价。
	if p.Kind == app.ProductKindQuota && p.TierMask != 0 {
		productTier := app.SingleTierOf(p.TierMask)
		if payg, ok := s.App.PaygComparePriceSet(productTier, userTier); ok {
			// 卡片上的「比按量省」与弹窗默认假设必须同源：97% 命中、
			// 0.5% 输出，均衡版峰谷各半。旧值用 92% 标定结构 + 真实峰谷
			// 占比，和弹窗各说一套，用户会以为数字被改过。
			balanced := app.PlanVersionOf(&p) == "50"
			paygUnit = payg.UnitAt(0.97, 0.005, balanced) // CrossFactor=1，同档标准价
			if paygUnit > 0 && unit > 0 {
				savePct = int((1 - unit/paygUnit) * 100)
			}
			out["payg_unit_price"] = paygUnit
			out["save_percent"] = savePct
			// 低等级买家跨档时的真实按量价另存，弹窗单独展示；不混入
			// 「套餐 > 同档按量 > 官方」的主比较。
			yourPayg := payg
			yourPayg.CrossFactor = payg.YourCrossFactor
			yourUnit := yourPayg.UnitAt(0.97, 0.005, balanced)
			out["your_payg_unit_price"] = yourUnit
			out["payg_basis"] = "97%命中 / 2.5%未命中 / 0.5%输出；" + map[bool]string{true: "峰谷各半", false: "全峰价"}[balanced]
			out["compare"] = map[string]any{
				"payg":          payg,
				"official":      app.OfficialComparePriceSet(),
				"version":       app.PlanVersionOf(&p),
				"fx":            app.OfficialCNYPerUSD,
				"default_hit":   0.97,
				"default_out":   0.005,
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

// userProductsHandler 路由适配器（签名收窄到本域需要的参数）
func userProductsHandler(s *Server, w http.ResponseWriter, r *http.Request, _ string, _ *session, user map[string]any) {
	s.userProductsPublic(w, r, appInt(user, "id"))
}

// planKindLabel 商品类型 → 用户能看懂的通道名（2026-12-05）
//
// 用户端只有两种买法，但商品表里有三种 kind。必须把它翻译成
// 「这条通道怎么计费」，否则用户在「档位月卡」和「额度包」之间
// 只能看名字猜，而这两个商品的计费方式**完全不同**：
//
//	tier  档位月卡 → 按量付费时不再被跨档加价（钱还是从余额扣）
//	quota 额度包   → 扣包内 token，不动余额
//
// 不在前端硬编码这张映射：渠道与话术会变，写死在前端等于每次改都要发版。
func planKindLabel(kind string) (channel, billing string) {
	switch kind {
	case "tier":
		return "档位月卡", "按量付费（余额扣费，不再跨档加价）"
	case "quota":
		return "额度包", "Token Plan（扣包内 token，不动余额）"
	case "topup":
		return "余额充值", "直接充进余额"
	}
	return kind, ""
}

// userProductsPublic 可购买的商品列表
//
// **库存为 0 的商品也会返回**，这是本接口唯一容易写错的地方：
// 过滤掉它们，用户看到的就是「商品消失了」而不是「卖完了」，
// 而这两种反馈对购买决策的影响完全不同——前者像是页面出错，
// 后者是明确的「下次早点来」。前端据 stock 决定显示「已售罄」并置灰按钮。
//
// 下架（enabled=0）的商品不返回：下架就是「不让卖了」，
// 与「卖完了」是两件事，前者不该让用户看到。
// uid 用于按等级定价（见 app/productprice.go）。为 0 时按初级档算价——
// 这是「先按最贵算」的安全方向，不会给未登录用户一个不该有的折扣。
func (s *Server) userProductsPublic(w http.ResponseWriter, _ *http.Request, uid int) {
	list, err := s.App.ProductsPublic()
	if err != nil {
		apiErr(w, "读取商品失败", 500)
		return
	}
	// 档位只算一次：ProductPriceFor 内部每次都查 3 次库，24 个商品
	// 就是 24 次完全相同的查询（实测占整页 88% 耗时）。见 productprice_batch.go。
	priceCtx := s.App.NewProductPriceContext(uid)
	items := make([]map[string]any, 0, len(list))
	for _, p := range list {
		channel, billing := planKindLabel(p.Kind)
		// 实付价按当前登录用户的档位算（2026-12-05）：同一个包，
		// 初级用户买「最高档包」曾要付跨档加价；现在买包不加价，最高档用户买是原价。
		// 列表必须直接给「他要付的价」，不能只给基准价让前端自己乘——
		// 用户看到「9.9 元」下单却扣 19.8，那就是误导性定价。
		payFen := priceCtx.Price(&p)
		items = append(items, s.productQuote(uid, p, payFen, channel, billing))
	}
	// 换算依据随列表一起下发：用户拿这个数就能自己复算，
	// 不必去猜「计费 token 和原始 token 怎么换算」（见 app/productquote.go）。
	//
	// 命中率与倍数都取自 app 包，**不在这里写死**：写死的话改了估算参数
	// 页面说明就会与实际算额度用的口径不一致，而用户正是按这行说明复算的。
	estimate := map[string]any{
		"cache_hit":    app.PlanEstimateCacheHit(),
		"raw_per_bill": app.PlanRawTokenEstimate(),
		// 自定义额度包（2026-12-08）：前端要按「金额 ↔ 额度」即时换算，
		// 而换算需要三个只由后端定义的东西——标定基准（在 pricing 里）、
		// 四档倍率（同上）、以及**该用户自己的档位 + 跨档倍率表**。
		//
		// 前两个 plan-pricing.js 已经在用；后两个只有本接口知道「当前用户是
		// 谁」，所以在这里下发。不下发的话前端只能假设「用户档位 = 商品档位」，
		// 而真实用户低一档时页面会少算一次跨档加价——下单金额对不上。
		"user_tier":  s.App.ProductUserTier(uid),
		"cross_tier": app.CrossTierFactorTable(),
		// 上下限与后端校验同源（app.CustomMinFen() / CustomMaxFen()）：
		// 前端提前拦一次只是省一次白跑的下单请求，权威校验仍在服务端。
		"custom_min_fen": app.CustomMinFen(),
		"custom_max_fen": app.CustomMaxFen(),
		// 2026-12-07：额度单位就是原始 token（缓存命中不打折），
		// 所以这句话不再有「折算」二字。留 raw_per_bill 字段是为了
		// 前端契约不破（它读这个键决定要不要显示换算说明），值恒为 1。
		"note": "额度按 token 总数计：输入（含缓存命中）+ 输出累加，" +
			"达到额度即用完。卡片上的数字就是可用 token 数，无需换算。",
	}
	// 定价基准一并下发（2026-12-06）：前端 plan-pricing.js 曾把 Flash 峰谷价
	// 写死在源码里，改价后漂移 15.4%。现在价格只从后端来——同一份数据
	// 也由 ?route=plan_pricing 提供，这里顺手带上省掉一次请求。
	//
	// 读不到费率时**不加这个键**：前端 setBasis 拿到 undefined 会走降级，
	// 比下发一个 available=false 的空壳更省事，也避免两处契约分叉。
	if basis, ok := s.App.PlanPricing(); ok {
		estimate["pricing"] = basis.PlanPricingMap()
		estimate["pricing"].(map[string]any)["available"] = true
		estimate["pricing"].(map[string]any)["flash_unit_price"] = app.PlanBaselineUnitPrice(basis)
	}
	apiOK(w, map[string]any{
		"items":    items,
		"estimate": estimate,
	})
}
