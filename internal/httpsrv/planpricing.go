// 定价换算参数下发（2026-12-06）：把 plan-pricing.js 需要的基准价从后端给。
//
// ## 为什么需要这个接口
//
// static/js/plan-pricing.js 曾把 Flash 峰谷价写死在源码里
// （PEAK = 1.6/6.4/0.032）。2026-12-06 price_rules 改成八折后，前端常量
// 没跟着改，两套换算漂移 15.4%：后台按旧价算出的 token_limit 比应有值
// 少 13.3%，用户按页面说明复算也对不上。
//
// 修法不是「改一下前端常量」——那样下次改价还会再漂一次。价格只从
// 一个地方来：本接口读 price_rules 的基准模型，前端只保留纯公式。
//
// ## 两端都要用，所以两端各登记一条路由
//
// 后台建包（admin-products-plan-calc.js）与用户端说明卡
// （user-shop-plan-note.js）必须用**同一份**基准价，否则「后台按 A 算、
// 用户看到 B 算」——那正是本接口要消灭的漂移。
//
// 管理端与用户端是两套独立会话（token 不通用），所以不能只登一条：
// 各自在自己的路由表里加一行，指向同一个 handler。
//
// ## 只读、不含敏感信息
//
// 返回的是**挂牌销售价**（用户本来就能在价格页看到），不含上游进价、
// 不含任何凭据。因此标 ro 允许 GET。
package httpsrv

import (
	"net/http"

	"aiapigo/internal/app"
)

// planPricingPayload 组装定价基准的下发结构
//
// 读不到费率时只回 available=false，**不下发 0**：前端拿到 0 会算出
// 「所有商品都无限划算」，比不展示更糟（见 app/planpricing.go 的说明）。
func (s *Server) planPricingPayload() map[string]any {
	basis, ok := s.App.PlanPricing()
	if !ok {
		return map[string]any{
			"available": false,
			"note":      "基准费率暂不可读，前端应退回不展示换算依据，不要自行假设价格。",
		}
	}
	out := basis.PlanPricingMap()
	out["available"] = true
	// 一并给出折算后的「元/百万计费 token」，供前端做量级自检：
	// 前端公式与后端 unitFromPriceRule 同源，但两边各写一份算术时
	// 容易在「乘以/除以命中率」上写反，给一个后端算好的数即可交叉验证。
	out["flash_unit_price"] = app.PlanBaselineUnitPrice(basis)
	// 额度标定基准（元/百万**原始** token）与包倍率一起下发：
	// 后台新建包必须用「售价 ÷ (基准 × 倍率)」算额度，不能用
	// 「按量价 × 折扣」——那是旧定价模型，算出来的包会与既有 24 个
	// 包的标定口径不一致（实测偏差 62%~74%）。
	//
	// 2026-12-11：这几个基准已可后台配置，**不要再从常量取**——
	// 常量是出厂默认值，覆盖上去会让后台改的参数永远下不到前端，
	// 表现为「后台改了、建包页还是按旧值算」。
	p := s.App.PlanParams()
	out["plan_base_unit"] = p.BaseUnit
	out["plan_base_unit_balanced"] = p.BaseUnitBalanced
	out["plan_base_unit_balanced_lite"] = p.BaseUnitBalancedLite
	// 谷价版基准：全峰版的一半。前端在看「备注写谷价版」的商品建包页时用它标定，
	// 不随基础 plan_pricing 一起下发的话，换算器里会缺一个数。
	out["plan_base_unit_valley"] = p.BaseUnitValley
	out["tier_multiplier"] = p.TierMultiplierMap()
	// 按量付费档位百分比（相对官方挂牌价）：用户端要展示「折扣由后台控制」，
	// 实际峰价/谷价也要能看到，不能只在后台配了却在前端藏着。
	out["payg_tier_pct"] = s.App.PaygTierPctMap()
	out["plan_params"] = p.Map()
	return out
}

// adminPlanPricing 管理端：GET ?route=plan_pricing
func (s *Server) adminPlanPricing(w http.ResponseWriter, r *http.Request, _ string, _ *session) {
	apiOK(w, s.planPricingPayload())
}

// userPlanPricingHandler 用户端：GET ?route=plan_pricing
func userPlanPricingHandler(s *Server, w http.ResponseWriter, r *http.Request, _ string, _ *session, _ map[string]any) {
	apiOK(w, s.planPricingPayload())
}
