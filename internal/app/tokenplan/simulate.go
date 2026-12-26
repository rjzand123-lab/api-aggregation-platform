// 套餐模拟定价（p6 §3.3 / §4.4 / 任务 6.11）：纯函数、只读、无副作用。
// 回答管理员卖套餐前要看清的四件事：① 额度能撑多少 token（不同模型消耗速度不同）；② 平台预计要付多少上游成本；
// ③ 平台能剩多少收入（售价 − 上游成本）；④ 有没有「高危模型」把额度烧穿、导致亏损。
// 口径：金额一律 µ 元（int64），乘法走 money.MulDiv/MulPercent 的 roundHalfUp；模型费率以「µ 元 / 百万 token」整数传入；
// 消耗速度 = Σ 每百万原始 token 的计费 token ÷ 1e6；模型倍率 = 模型加权成本 ÷ 锚模型成本；额度按 Plan.QuotaTokens 计算。
package tokenplan

import (
	"fmt"
	"math"
	"sort"

	"aiapigo/internal/app/money"
)

// ModelRate 一个模型的三项费率（µ 元 / 百万 token）与加权系数
//
// 三项费率与现有价格结构对应：input=未命中输入、output=输出、cache_read=缓存命中。
// 加权系数恒定为「未命中/命中/输出」三类 token 的占比（百万分比，合计应 ≈ 1_000_000）。
type ModelRate struct {
	Model       string `json:"model"`
	PoolCode    string `json:"pool_code"`
	InputU      int64  `json:"input_u"`      // 未命中输入费率 µ 元/百万 token
	OutputU     int64  `json:"output_u"`     // 输出费率
	CacheReadU  int64  `json:"cache_read_u"` // 缓存命中输入费率
	InputShare  int64  `json:"input_share"`  // 未命中占比（millionths）
	OutputShare int64  `json:"output_share"` // 输出占比（millionths）
	CacheShare  int64  `json:"cache_share"`  // 缓存命中占比（millionths）
	// TokenMultiplier 显式指定的额度倍率（millionths，0 = 按「模型成本 ÷ 锚模型成本」自动推导，与 CrossModelMultiplier 同向）。
	//
	// 为什么要能显式给：套餐若把高危模型按 1:1 消耗额度（倍率 1.0 而不是成本比），同一份额度能跑更多原始 token，
	// 上游成本就可能超过售价——这正是模拟定价要提前标出的亏损场景。自动推导只反映「按成本比定倍率」的默认盘。
	TokenMultiplier int64 `json:"token_multiplier"`
}

// SimInput 模拟定价入参
type SimInput struct {
	// PlanName 可选，仅用于结果回显
	PlanName string `json:"plan_name"`
	// PoolCode 套餐所属资源池
	PoolCode string `json:"pool_code"`
	// PricePaidU 售价（µ 元）
	PricePaidU int64 `json:"price_paid_u"`
	// QuotaTokens 套餐额度（token）
	QuotaTokens int64 `json:"quota_tokens"`
	// Anchor 锚模型费率（倍率分母，必须是套餐资源池的基准模型）
	Anchor ModelRate `json:"anchor"`
	// Models 候选模型列表（可为空：此时只按锚模型算一条基准项）
	Models []ModelRate `json:"models"`
	// ValidDays 有效期天数（仅回显；0 永久）
	ValidDays int `json:"valid_days"`
}

// ModelSim 一个模型的模拟结果
type ModelSim struct {
	Model    string `json:"model"`
	PoolCode string `json:"pool_code"`

	// EffectiveCostPerM 该模型按份额加权的成本（µ 元 / 百万原始 token，含三次费率加权）
	EffectiveCostPerM int64 `json:"effective_cost_per_m"`
	// TokenMultiplier 该模型相对锚模型的额度倍率（millionths，1_000_000 = 1.0）
	TokenMultiplier int64 `json:"token_multiplier"`
	// ConsumptionRatePPM 额度消耗速率：每 1M 原始 token 扣多少额度（millionths of token）
	ConsumptionRatePPM int64 `json:"consumption_rate_ppm"`
	// TokensSupported 额度能撑的原始 token 数（Quota / 消耗速率）
	TokensSupported int64 `json:"tokens_supported"`
	// UpstreamCostU 跑满额度时平台要付的上游成本（µ 元）
	UpstreamCostU int64 `json:"upstream_cost_u"`
	// RevenueU 平台收入（售价，µ 元）
	RevenueU int64 `json:"revenue_u"`
	// MarginU 毛利（售价 − 上游成本，µ 元；负数 = 亏损）
	MarginU int64 `json:"margin_u"`
	// MarginPPM 毛利率（millionths；售价为 0 时按 0）
	MarginPPM int64 `json:"margin_ppm"`
	// RiskFlag 是否高危：毛利为负（跑满额度亏损）或毛利率低于阈值
	RiskFlag bool `json:"risk_flag"`
	// RiskReason 风险原因（空 = 无风险）
	RiskReason string `json:"risk_reason"`
}

// SimResult 模拟定价结果（预览项齐全）
type SimResult struct {
	PlanName    string `json:"plan_name"`
	PoolCode    string `json:"pool_code"`
	PricePaidU  int64  `json:"price_paid_u"`
	PriceFmt    string `json:"price_fmt"`
	QuotaTokens int64  `json:"quota_tokens"`
	ValidDays   int    `json:"valid_days"`
	// CostPerTokenU 每 token 的售价（µ/百万 token 折算，供直观比较）
	CostPerMTokensU int64 `json:"cost_per_m_tokens_u"`
	// UpstreamCostU 锚模型口径下跑满额度的上游成本
	UpstreamCostU int64 `json:"upstream_cost_u"`
	// MarginU 锚模型口径毛利
	MarginU int64 `json:"margin_u"`
	// MarginPPM 锚模型口径毛利率（millionths）
	MarginPPM int64 `json:"margin_ppm"`
	// Models 各模型模拟项（含锚模型基准项）
	Models []ModelSim `json:"models"`
	// 汇总风险
	AnyRisk    bool     `json:"any_risk"`
	RiskModels []string `json:"risk_models"`
	// 汇总数值（所有模型中最差/最好）
	WorstMarginU int64 `json:"worst_margin_u"`
	BestMarginU  int64 `json:"best_margin_u"`
	BestTokens   int64 `json:"best_tokens"`
	WorstTokens  int64 `json:"worst_tokens"`
}

// RiskThresholdPPM 高危模型毛利率阈值：低于 10% 视为潜在亏损风险（含负毛利）
const RiskThresholdPPM int64 = 100_000

// Simulate 套餐模拟定价：给定售价/额度/模型组合，输出预览项（纯函数，无副作用）
//
// 校验：售价 > 0、额度 > 0、资源池合法（不合法返回错误）。
// 输入非法时返回 error 而不是 panic：接口层要能把它当 400 返回。
func Simulate(in SimInput) (SimResult, error) {
	if in.PricePaidU <= 0 {
		return SimResult{}, fmt.Errorf("simulate: 售价必须为正")
	}
	if in.QuotaTokens <= 0 {
		return SimResult{}, fmt.Errorf("simulate: 额度必须为正")
	}
	if _, ok := PoolByCode(in.PoolCode); !ok {
		return SimResult{}, fmt.Errorf("%w: %q", ErrPoolInvalid, in.PoolCode)
	}
	if in.PricePaidU < 0 || in.QuotaTokens < 0 {
		return SimResult{}, fmt.Errorf("simulate: 金额/额度非法")
	}
	if math.IsNaN(float64(in.PricePaidU)) || math.IsNaN(float64(in.QuotaTokens)) {
		return SimResult{}, fmt.Errorf("simulate: 输入非法")
	}
	anchorShare := normalizeRate(in.Anchor, in.PoolCode)
	anchorCost := effectiveCostPerM(anchorShare)

	models := make([]ModelSim, 0, len(in.Models)+1)
	// 锚模型基准项（没有传 Models 时唯一一项）
	seen := map[string]bool{}
	appendModel := func(r ModelRate) error {
		name := r.Model
		if name == "" {
			name = "anchor"
		}
		if seen[name] {
			return nil
		}
		seen[name] = true
		m := simulateOne(in, anchorCost, r)
		models = append(models, m)
		return nil
	}
	if err := appendModel(in.Anchor); err != nil {
		return SimResult{}, err
	}
	for _, r := range in.Models {
		if err := appendModel(r); err != nil {
			return SimResult{}, err
		}
	}

	// 排序：按毛利率升序（风险大的在前），便于界面先看到亏损项
	sort.SliceStable(models, func(i, j int) bool {
		if models[i].MarginPPM != models[j].MarginPPM {
			return models[i].MarginPPM < models[j].MarginPPM
		}
		return models[i].Model < models[j].Model
	})

	res := SimResult{
		PlanName:    in.PlanName,
		PoolCode:    in.PoolCode,
		PricePaidU:  in.PricePaidU,
		PriceFmt:    money.Format(in.PricePaidU),
		QuotaTokens: in.QuotaTokens,
		ValidDays:   in.ValidDays,
		Models:      models,
	}
	// 每百万 token 的售价（售价 ÷ 额度 × 1e6，四舍五入）
	if perM, err := money.MulDiv(in.PricePaidU, money.Mill, in.QuotaTokens); err == nil {
		res.CostPerMTokensU = perM
	}
	// 锚模型口径
	anchorSim := findModel(models, in.Anchor.Model)
	if anchorSim.Model == "" {
		anchorSim = models[0]
	}
	res.UpstreamCostU = anchorSim.UpstreamCostU
	res.MarginU = anchorSim.MarginU
	res.MarginPPM = anchorSim.MarginPPM

	for i, m := range models {
		if m.RiskFlag {
			res.AnyRisk = true
			res.RiskModels = append(res.RiskModels, m.Model)
		}
		if i == 0 {
			res.WorstMarginU = m.MarginU
			res.BestMarginU = m.MarginU
			res.BestTokens = m.TokensSupported
			res.WorstTokens = m.TokensSupported
		}
		if m.MarginU < res.WorstMarginU {
			res.WorstMarginU = m.MarginU
		}
		if m.MarginU > res.BestMarginU {
			res.BestMarginU = m.MarginU
		}
		if m.TokensSupported < res.WorstTokens {
			res.WorstTokens = m.TokensSupported
		}
		if m.TokensSupported > res.BestTokens {
			res.BestTokens = m.TokensSupported
		}
	}
	return res, nil
}

// findModel 在结果里找某个模型项（找不到返回零值）
func findModel(ms []ModelSim, name string) ModelSim {
	for _, m := range ms {
		if m.Model == name {
			return m
		}
	}
	return ModelSim{}
}

// normalizeRate 规范化一个模型费率（补缺省份额 / 命名）
func normalizeRate(r ModelRate, poolCode string) ModelRate {
	if r.Model == "" {
		r.Model = "anchor"
	}
	if r.PoolCode == "" {
		r.PoolCode = poolCode
	}
	if r.InputU < 0 {
		r.InputU = 0
	}
	if r.OutputU < 0 {
		r.OutputU = 0
	}
	if r.CacheReadU < 0 {
		r.CacheReadU = 0
	}
	// 份额缺省：未命中/输出/缓存全 0 时按 90%/8%/2%（现有 93/6/1 与 95/0.6 之间取中，
	// 仅当调用方没给份额时才用）——调用方实际应传入真实画像份额。
	if r.InputShare == 0 && r.OutputShare == 0 && r.CacheShare == 0 {
		r.InputShare = 900_000
		r.OutputShare = 80_000
		r.CacheShare = 20_000
	}
	if r.InputShare < 0 {
		r.InputShare = 0
	}
	if r.OutputShare < 0 {
		r.OutputShare = 0
	}
	if r.CacheShare < 0 {
		r.CacheShare = 0
	}
	return r
}

// effectiveCostPerM 加权成本：Σ(份额 × 费率)（µ 元 / 百万原始 token）
//
// 每项 = roundHalfUp(份额 × 费率 / 1e6)；三项相加。份额合计不必恰为 1e6
// （允许用户画像份额略偏），不强行归一。
func effectiveCostPerM(r ModelRate) int64 {
	var sum int64
	add := func(share, rate int64) {
		if share <= 0 || rate <= 0 {
			return
		}
		if v, err := money.MulDiv(share, rate, money.Mill); err == nil {
			sum += v
		}
	}
	add(r.InputShare, r.InputU)
	add(r.OutputShare, r.OutputU)
	add(r.CacheShare, r.CacheReadU)
	return sum
}

// simulateOne 单个模型的模拟项
func simulateOne(in SimInput, anchorCost int64, r ModelRate) ModelSim {
	rr := normalizeRate(r, in.PoolCode)
	cost := effectiveCostPerM(rr)
	m := ModelSim{
		Model:             rr.Model,
		PoolCode:          rr.PoolCode,
		EffectiveCostPerM: cost,
		RevenueU:          in.PricePaidU,
		TokenMultiplier:   money.Mill,
	}
	// 额度倍率：显式给定优先（>0），否则按「模型成本 ÷ 锚模型成本」自动推导
	//（四舍五入到 millionths；锚模型成本为 0 或缺省时按 1）。
	switch {
	case rr.TokenMultiplier > 0:
		m.TokenMultiplier = rr.TokenMultiplier
	case anchorCost > 0 && cost > 0 && cost != anchorCost:
		if mult, err := money.MulDiv(cost, money.Mill, anchorCost); err == nil && mult > 0 {
			m.TokenMultiplier = mult
		}
	}
	if m.TokenMultiplier <= 0 {
		m.TokenMultiplier = money.Mill
	}
	// 消耗速率：每百万原始 token 扣多少额度
	// 额度消耗速率(millionths token) = 倍率 × (计费 token 数 / 原始 token 数)
	// 本项目三口径下（hit+miss+out，缓存不打折）计费 token 数恒等于原始 token 数，
	// 所以速率 = TokenMultiplier。若将来引入缓存折算，只需改这里一个系数。
	m.ConsumptionRatePPM = m.TokenMultiplier
	// 能撑的原始 token 数 = 额度 ÷ 速率
	if m.ConsumptionRatePPM > 0 {
		if n, err := money.MulDiv(in.QuotaTokens, money.Mill, m.ConsumptionRatePPM); err == nil {
			m.TokensSupported = n
		}
	}
	// 上游成本 = 能撑的 token 数 × 加权成本（µ/百万）÷ 1e6
	if m.TokensSupported > 0 && cost > 0 {
		if c, err := money.MulDiv(m.TokensSupported, cost, money.Mill); err == nil {
			m.UpstreamCostU = c
		}
	}
	m.MarginU = m.RevenueU - m.UpstreamCostU
	if m.RevenueU > 0 {
		if p, err := money.MulDiv(m.MarginU, money.Mill, m.RevenueU); err == nil {
			m.MarginPPM = p
		}
	}
	// 风险判定
	switch {
	case m.MarginU < 0:
		m.RiskFlag = true
		m.RiskReason = fmt.Sprintf("亏损：跑满额度上游成本 %s 超过售价 %s", money.Format(m.UpstreamCostU), money.Format(m.RevenueU))
	case m.MarginPPM < RiskThresholdPPM:
		m.RiskFlag = true
		m.RiskReason = fmt.Sprintf("毛利过低：毛利率 %.2f%% 低于安全线 %.2f%%",
			float64(m.MarginPPM)/10000, float64(RiskThresholdPPM)/10000)
	}
	return m
}
