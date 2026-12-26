// 阶段 7 T7.10：异常消费检测规则（纯函数，可单测）。
//
// 三类信号（§2 T7.10）：
//  1. 消费速率异常：短窗内单 Key 花费/请求数远超自身历史速率；
//  2. 单日消费相对基线突变：当日花费相对基线（近 N 天中位数）的倍数；

//  3. 异常模型单价：该 Key 某模型的单价远高于它的基线单价（换模型/刷量）。

// 为什么不只看绝对金额：不同用户规模差几个数量级，绝对阈值要么误伤大户、
// 要么放过小号刷量。所以统一用「相对自身基线」的倍数判定，并用最小样本
// 数（MinBaseline）挡住「没有历史就不该判异常」的冷启动误报。

// 本文件只判定、不写库、不自动禁用：命中由 app 层落 risk_events，默认
// action=alert（§4.3）；自动禁用需 settings 显式开关（app.RiskAutoDisableKey）。
package risk

import (
	"time"
)

// 异常消费规则码（写进 detail.rule，便于人工判断）
const (
	AnomalyRuleSpendRate    = "spend_rate"  // 短窗消费速率远超历史
	AnomalyRuleDailySpike   = "daily_spike" // 单日消费相对基线突变
	AnomalyRuleUnitPrice    = "unit_price"  // 异常模型单价
	AnomalyRuleRequestBurst = "req_burst"   // 短窗请求数远超历史（刷量）
)

// AnomalyConfig 异常消费检测阈值（可配置；nil 字段由 Normalize 填默认）。
//
// 字段用指针：nil = 用默认值，显式 0 = 关闭对应规则或取消下限。
// 为什么不用「0 = 默认」：下限类字段的 0 有真实含义（不设下限），
// 用 0 当默认值会让管理员无法把某个下限调成 0。

type AnomalyConfig struct {
	Window              *time.Duration // 短窗长度（速率判定），默认 10 分钟
	RateMultiplier      *float64       // 当前速率 / 基线速率 达到即命中，默认 5.0；0=关该规则
	SpendFloor          *float64       // 短窗花费下限（元），默认 1.0
	DailyMultiplier     *float64       // 当日花费 / 基线 达到即命中，默认 4.0
	DailyFloor          *float64       // 当日花费下限（元），默认 5.0
	BaselineDays        *int           // 基线取近 N 天，默认 7
	MinBaselineSamples  *int           // 基线最少样本数，默认 3（冷启动不判）
	UnitPriceMultiplier *float64       // 当前单价 / 基线单价 达到即命中，默认 5.0
	UnitPriceFloor      *float64       // 单价下限（元/次），默认 0.1（防 0 价放大）
	RequestFloor        *int           // 短窗请求数下限，默认 20（防个位数误报）
	RequestMultiplier   *float64       // 短窗请求数 / 基线 达到即命中，默认 5.0
}

// AnomalyDefaultConfig 默认阈值：偏保守，宁可漏报也不误伤正常流量。
func AnomalyDefaultConfig() AnomalyConfig {
	return AnomalyConfig{
		Window:              durPtr(10 * time.Minute),
		RateMultiplier:      f64Ptr(5.0),
		SpendFloor:          f64Ptr(1.0),
		DailyMultiplier:     f64Ptr(4.0),
		DailyFloor:          f64Ptr(5.0),
		BaselineDays:        intPtr(7),
		MinBaselineSamples:  intPtr(3),
		UnitPriceMultiplier: f64Ptr(5.0),
		UnitPriceFloor:      f64Ptr(0.1),
		RequestFloor:        intPtr(20),
		RequestMultiplier:   f64Ptr(5.0),
	}
}

// Normalize 把 nil 字段填默认值；负值回退默认（脏配置不能让倍率变负）。
// 显式 0 保留：倍率 0 = 关闭该规则；下限 0 = 不设下限。
func (c AnomalyConfig) Normalize() AnomalyConfig {
	d := AnomalyDefaultConfig()
	if c.Window == nil || *c.Window <= 0 {
		c.Window = d.Window
	}
	if c.RateMultiplier == nil || *c.RateMultiplier < 0 {
		c.RateMultiplier = d.RateMultiplier
	}
	if c.SpendFloor == nil {
		c.SpendFloor = d.SpendFloor
	} else if *c.SpendFloor < 0 {
		c.SpendFloor = f64Ptr(0) // 负下限无意义，收敛为 0（不设下限）而不是默认值
	}
	if c.DailyMultiplier == nil || *c.DailyMultiplier < 0 {
		c.DailyMultiplier = d.DailyMultiplier
	}
	if c.DailyFloor == nil {
		c.DailyFloor = d.DailyFloor
	} else if *c.DailyFloor < 0 {
		c.DailyFloor = f64Ptr(0)
	}
	if c.BaselineDays == nil || *c.BaselineDays <= 0 {
		c.BaselineDays = d.BaselineDays
	}
	if c.MinBaselineSamples == nil || *c.MinBaselineSamples < 0 {
		c.MinBaselineSamples = d.MinBaselineSamples
	}
	if c.UnitPriceMultiplier == nil || *c.UnitPriceMultiplier < 0 {
		c.UnitPriceMultiplier = d.UnitPriceMultiplier
	}
	if c.UnitPriceFloor == nil {
		c.UnitPriceFloor = d.UnitPriceFloor
	} else if *c.UnitPriceFloor < 0 {
		c.UnitPriceFloor = f64Ptr(0)
	}
	if c.RequestFloor == nil {
		c.RequestFloor = d.RequestFloor
	} else if *c.RequestFloor < 0 {
		c.RequestFloor = intPtr(0)
	}
	if c.RequestMultiplier == nil || *c.RequestMultiplier < 0 {
		c.RequestMultiplier = d.RequestMultiplier
	}
	return c
}

// f64Ptr 构造 float64 指针（与 intPtr/durPtr 同用）。
func f64Ptr(v float64) *float64 { return &v }

// SpendSample 一次消费样本（一次请求/一次汇总皆可）。
type SpendSample struct {
	At     time.Time
	Amount float64 // 花费（元）
	Model  string  // 模型名（单价判定用；空 = 不参与单价判定）
	Tokens int     // 用量（可选，仅展示）
}

// AnomalyBaseline 该 Key 的历史基线（由调用方聚合近 N 天得到）。
// 全部为「每次请求平均」口径，与 SpendSample 对齐。
type AnomalyBaseline struct {
	AvgSpendPerRequest float64 // 历史每次请求平均花费（元）
	AvgReqPerWindow    float64 // 历史每个 Window 的平均请求数
	AvgUnitPrice       float64 // 历史平均单价（元/请求）
	Samples            int     // 基线样本数（请求数或天数），0 = 无历史
}

// AnomalyHit 命中结果。
type AnomalyHit struct {
	Rule     string  // 规则码（AnomalyRule*）
	Severity int     // 1=info 2=warn 3=high
	Reason   string  // 人读原因（写 detail；不含 Key 明文）
	Value    float64 // 触发值（当前倍数/单价）
	Baseline float64 // 基线值
}

// EvaluateAnomaly 判定一组短窗消费样本相对基线是否异常。
//
// 入参：
//   - win: 本次待判定窗口内的样本（已按 Window 截好）；
//   - base: 该 Key 的历史基线；

//   - cfg: 阈值。

// 判定顺序：速率 → 请求数 → 单价 → 单日突变。命中一条即返回。
// 任何「基线样本不足」都直接放行（冷启动不误报，见 MinBaselineSamples）。
func EvaluateAnomaly(win []SpendSample, base AnomalyBaseline, cfg AnomalyConfig) *AnomalyHit {
	c := cfg.Normalize()
	if len(win) == 0 {
		return nil
	}
	// 冷启动：没有足够历史就不判（否则新 Key 第一波流量必命中）
	if base.Samples < *c.MinBaselineSamples {
		return nil
	}
	var totalSpend float64
	for _, s := range win {
		if s.Amount > 0 {
			totalSpend += s.Amount
		}
	}
	// 1) 短窗消费速率：以「每次请求平均花费 × 请求数」推期望，再比倍数
	if base.AvgSpendPerRequest > 0 && totalSpend >= *c.SpendFloor-ratioEpsilon && *c.RateMultiplier > 0 {
		expected := base.AvgSpendPerRequest * float64(len(win))
		ratio := totalSpend / expected
		if ratio >= *c.RateMultiplier-ratioEpsilon {
			return &AnomalyHit{
				Rule: AnomalyRuleSpendRate, Severity: 2,
				Reason: "短窗消费速率远超历史基线",
				Value:  ratio, Baseline: base.AvgSpendPerRequest,
			}
		}
	}
	// 2) 短窗请求数突增（刷量）：只对明显高于基线的请求数判
	if base.AvgReqPerWindow > 0 && len(win) >= *c.RequestFloor && *c.RequestMultiplier > 0 {
		ratio := float64(len(win)) / base.AvgReqPerWindow
		if ratio >= *c.RequestMultiplier-ratioEpsilon {
			return &AnomalyHit{
				Rule: AnomalyRuleRequestBurst, Severity: 2,
				Reason: "短窗请求数远超历史基线",
				Value:  ratio, Baseline: base.AvgReqPerWindow,
			}
		}
	}
	// 3) 异常模型单价：当前窗口的平均单价 vs 历史基线单价
	if base.AvgUnitPrice > 0 && *c.UnitPriceMultiplier > 0 {
		avgPrice := totalSpend / float64(len(win))
		if avgPrice >= *c.UnitPriceFloor-ratioEpsilon {
			ratio := avgPrice / base.AvgUnitPrice
			if ratio >= *c.UnitPriceMultiplier-ratioEpsilon {
				return &AnomalyHit{
					Rule: AnomalyRuleUnitPrice, Severity: 2,
					Reason: "模型单价明显高于历史基线",
					Value:  ratio, Baseline: base.AvgUnitPrice,
				}
			}
		}
	}
	return nil
}

// ratioEpsilon 浮点比较容差：比率这类除法的结果可能是 4.999999999 或 5.000000001。
// 定价/消费是十进制小数，二进制表示的误差不能让「恰好到阈值」被漏掉。
const ratioEpsilon = 1e-9

// EvaluateDailySpike 判定单日消费相对基线的突变。
//
// 与 EvaluateAnomaly 分开：单日突变是「按天」粒度，样本是日汇总而非请求，
// 调用方已有日汇总数据（如 usage_daily），不必重新聚合请求日志。
func EvaluateDailySpike(todaySpend float64, baselineDaily float64, samples int, cfg AnomalyConfig) *AnomalyHit {
	c := cfg.Normalize()
	if samples < *c.MinBaselineSamples || baselineDaily <= 0 || *c.DailyMultiplier <= 0 {
		return nil
	}
	if todaySpend < *c.DailyFloor-ratioEpsilon {
		return nil
	}
	ratio := todaySpend / baselineDaily
	if ratio >= *c.DailyMultiplier-ratioEpsilon {
		return &AnomalyHit{
			Rule: AnomalyRuleDailySpike, Severity: 3,
			Reason: "单日消费相对近几天基线突变",
			Value:  ratio, Baseline: baselineDaily,
		}
	}
	return nil
}

// AnomalyDetail 命中结果 → 可写入 risk_events.detail 的脱敏上下文。
// 只含规则码/倍数/基线，不含 Key 明文与用户可识别的敏感字段。
func AnomalyDetail(hit *AnomalyHit) map[string]any {
	if hit == nil {
		return nil
	}
	return map[string]any{
		"rule":     hit.Rule,
		"reason":   hit.Reason,
		"value":    hit.Value,
		"baseline": hit.Baseline,
	}
}

// IsAnomalyHit 便捷判断：规则码是否属于异常消费类。
func IsAnomalyHit(rule string) bool {
	switch rule {
	case AnomalyRuleSpendRate, AnomalyRuleDailySpike, AnomalyRuleUnitPrice, AnomalyRuleRequestBurst:
		return true
	}
	return false
}
