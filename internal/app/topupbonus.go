// 充值加送：本金与加送都进充值余额（不过期、可用于买包）。
// 比例存 settings，默认 1.5%；异常值一律按 0，只允许少送不允许误送。
package app

import (
	"strconv"
	"strings"
)

// SettingTopupBonusPercent 充值加送比例（百分比，如 1.5 = 多送 1.5%）
const SettingTopupBonusPercent = "topup_bonus_percent"

// DefaultTopupBonusPercent 未配置时的默认加送比例（百分比）
const DefaultTopupBonusPercent = "1.5"

// MaxTopupBonusPercent 加送比例上限（100 = 充一百送一百）
//
// 设上限不是不信任配置，而是这个数一旦写成 10000，一次充值就把余额送穿；
// 后台输入框同样按这个值拦。
const MaxTopupBonusPercent = 100.0

// TopupBonusPercent 当前生效的加送比例（百分比）
//
// 夹在 0 ~ MaxTopupBonusPercent：负数会让加送变成倒扣，超大值是一针写错
// 就能把余额送穿的资损口子。
func (a *App) TopupBonusPercent() float64 {
	return clampTopupBonusPercent(a.SettingGet(SettingTopupBonusPercent, DefaultTopupBonusPercent))
}

// clampTopupBonusPercent 把配置原文解析成可用比例（异常一律 0）
//
// 单独拆出来是为了能脱离数据库单测：这条算式决定送多少钱，
// 必须能直接验证边界，而不是先搭一个 App。
func clampTopupBonusPercent(raw string) float64 {
	s := strings.TrimSpace(raw)
	if s == "" {
		return 0
	}
	v, err := strconv.ParseFloat(s, 64)
	if err != nil || v <= 0 {
		return 0
	}
	if v > MaxTopupBonusPercent {
		return MaxTopupBonusPercent
	}
	return v
}

// TopupBonusOf 本次充值金额对应的加送金额（元）
//
// 按分取整：加送是「按比例算出来的钱」，留到 6 位小数会让流水出现
// 0.000001 这种没有任何意义的尾数，对账时反而要多解释一句。
// 取整方向向下，平台不多送。
func (a *App) TopupBonusOf(amountYuan float64) float64 {
	return topupBonusOf(amountYuan, a.TopupBonusPercent())
}

// topupBonusOf 加送金额的纯算式（金额元 + 比例百分比 → 加送元）
func topupBonusOf(amountYuan, percent float64) float64 {
	if amountYuan <= 0 {
		return 0
	}
	if percent <= 0 {
		return 0
	}
	fen := int64(amountYuan * 100)
	bonusFen := int64(float64(fen) * percent / 100)
	if bonusFen <= 0 {
		return 0
	}
	return roundTo(float64(bonusFen)/100, 2)
}
