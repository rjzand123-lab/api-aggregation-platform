// 用户端商品接口（二）：商品列表与换算依据下发。
//
// 2026-12-11 从 userproducts.go 拆出（那边加完谷价版比价注释后超过 240 行死线）。
// 本文件的职责：可购买商品列表 + 换算依据（命中率/倍率/定价基准）+ 路由适配。
// 单品报价组装（productQuote，含版本比价口径）留在 userproducts.go。
package httpsrv

import (
	"aiapigo/internal/app"
	"net/http"
)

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
