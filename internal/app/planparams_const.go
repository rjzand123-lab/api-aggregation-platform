// 额度包计算参数的出厂默认值与设置键（2026-12-11 从 planparams.go 拆出）。
//
// ## 为什么单独成文件
//
// planparams.go 加入谷价版基准后到 259 行，超 240 死线。拆分依据是职责：
// 本文件是**纯数据**（常量清单 + 键名清单），那边是**机制**（读设置、
// 校验钳制、缓存、快照转 map）。
//
// 数据与机制分开的另一个好处：加一个参数时只需要动本文件的一行常量 +
// 一行键名，不必在一段长逻辑里找位置；而键名拼错的表现是「后台显示的值
// 与算额度用的值不同」，不会报错，所以键名必须集中在一处可逐行核对。
//
// 判据：这里只放「不依赖 App、不产生副作用」的字面量。任何需要读库、
// 需要默认值合并、需要缓存的逻辑都留在 planparams.go。
package app

// 出厂默认值（与历史常量逐字相同，改这里等于改全站口径，慎动）
const (
	defaultPlanBaseUnit             = 0.20561
	defaultPlanBaseUnitBalanced     = 0.15416
	defaultPlanBaseUnitBalancedLite = 0.17879
	// defaultPlanBaseUnitValley 谷价版标定基准：全峰版的一半（谷价 = 峰价 ÷ 2）。
	// 它成立的前提是「谷价版批次峰时一分额度都不扣」，见 usergrant/peak_cap.go。
	defaultPlanBaseUnitValley = 0.10280
	defaultPlanTierMult1      = 0.400
	defaultPlanTierMult2      = 0.410
	defaultPlanTierMult4      = 0.466
	defaultPlanTierMult8      = 0.477
	defaultPlanCacheHit       = 0.92
	defaultPlanOutputRatio    = 0.01
	defaultPlanBillPerRaw     = 1.0
	defaultPlanCustomMinFen   = 100
	defaultPlanCustomMaxFen   = 5000000
	// defaultPlanCacheDivisor 缓存命中输入计入额度时的除数（1 = 不打折）。
	// 这是**运行时扣减**参数，与上面「卖包标定」参数的影响面不同：
	// 改它会立刻改变所有存量包的消耗速度。
	defaultPlanCacheDivisor = 1
	// defaultPlanPeakShareOverride 峰时占比覆盖值；-1 = 按高峰时段表自动推算。
	defaultPlanPeakShareOverride = -1.0

	// 锚模型（deepseek-flash）的峰谷挂牌价，跨模型倍率的分母。
	// 2026-12-10 起是官方美元价 × 汇率 6.6721 × 0.8（谷价不再打八折）：
	//   命中 0.006×6.6721×0.8 = 0.03202608，取 0.032
	//   未命中 0.30×6.6721×0.8 = 1.601304，取 1.60
	//   输出 1.20×6.6721×0.8 = 6.405216，取 6.40
	defaultPlanAnchorPeakCached    = 0.032
	defaultPlanAnchorPeakInput     = 1.60
	defaultPlanAnchorPeakOutput    = 6.40
	defaultPlanAnchorOffpeakCached = 0.0160
	defaultPlanAnchorOffpeakInput  = 0.80
	defaultPlanAnchorOffpeakOutput = 3.20
)

// 设置键（写入与读取只认这一组常量，避免手写字符串拼错后静默回落默认值）
const (
	SettingKeyPlanBaseUnit             = "plan_base_unit"
	SettingKeyPlanBaseUnitBalanced     = "plan_base_unit_balanced"
	SettingKeyPlanBaseUnitBalancedLite = "plan_base_unit_balanced_lite"
	SettingKeyPlanBaseUnitValley       = "plan_base_unit_valley"
	SettingKeyPlanTierMult1            = "plan_tier_mult_1"
	SettingKeyPlanTierMult2            = "plan_tier_mult_2"
	SettingKeyPlanTierMult4            = "plan_tier_mult_4"
	SettingKeyPlanTierMult8            = "plan_tier_mult_8"
	SettingKeyPlanCacheHit             = "plan_cache_hit"
	SettingKeyPlanOutputRatio          = "plan_output_ratio"
	SettingKeyPlanBillPerRaw           = "plan_bill_per_raw"
	SettingKeyPlanCustomMinFen         = "plan_custom_min_fen"
	SettingKeyPlanCustomMaxFen         = "plan_custom_max_fen"
	// 运行时扣减 / 计价参数（单独分组，见下方 Runtime 标记）
	SettingKeyPlanCacheDivisor      = "plan_cache_divisor"
	SettingKeyPlanPeakShareOverride = "plan_peak_share_override"

	SettingKeyPlanAnchorPeakCached    = "plan_anchor_peak_cached"
	SettingKeyPlanAnchorPeakInput     = "plan_anchor_peak_input"
	SettingKeyPlanAnchorPeakOutput    = "plan_anchor_peak_output"
	SettingKeyPlanAnchorOffpeakCached = "plan_anchor_offpeak_cached"
	SettingKeyPlanAnchorOffpeakInput  = "plan_anchor_offpeak_input"
	SettingKeyPlanAnchorOffpeakOutput = "plan_anchor_offpeak_output"
)
