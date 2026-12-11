// 额度包计算参数的可配置化（2026-12-11）。
//
// ## 需求原话
//
// 「我们现在那些额度包的计算规则里面的数据，可以在管理员后台去进行设置，
// 就是每一个参数变量。我们额度包是通过金额加上一堆参数变量计算出来的，
// 对吧？然后我们要去修改那些参数变量。我们可以去进行修改哈。」
//
// ## 为什么必须集中成一份快照
//
// 在此之前，这条链路上的每个数都是散落的常量：三个标定基准在
// planbaseunit.go、四档倍率在 planmultiplier_tier.go、命中率与输出占比在
// productquote.go、换算倍数在 productquote.go。它们是「出厂默认值」，
// 改一次要发一次版。
//
// 现在把它们收成 PlanParams 一份不可变快照：读设置 → 校验钳制 → 缓存
// 5 秒。调用方（自定义包换算、后台换算器、商品重算、下发接口）全部读
// 同一个快照，不存在「页面按 A 算、发货按 B 算」的漂移。
//
// ## 哪些参数在这里，哪些不在这里（重要）
//
// **在这里的**是「卖包时给多少额度」这一类：
//
//	三档标定基准   售价 ÷ (基准 × 档位倍率) = 应得额度
//	四档倍率       同上
//	换算倍数       公式末尾的乘数（现为 1）
//	命中率/输出占比 只影响展示换算与对比页，不改已入库的额度
//	自定义上下限   用户自助填金额时的区间
//
// **不在这里的**是「运行时扣减」这一类：锚模型峰谷价、峰时占比、
// 缓存除数。它们直接乘在用户已买到手的额度上——改一个数，全站存量包的
// 消耗速度立刻变化，属于资金行为变更。需求方已明确「只影响之后新建或
// 手动改价的商品」，所以这一组保持代码常量，后台页面上只读展示、标明
// 为什么不开放。
//
// ## 为什么默认值仍是常量而不是写进库
//
// 空设置 = 用常量默认值。这样：① 新装库不需要预置 13 行 settings；
// ② 测试（连真库但不读设置）跑的就是出厂口径，与生产一致；
// ③ 管理员误删设置行时自动回落到已知安全值，而不是变成 0 算出无穷额度。
package app

// 出厂默认值（与历史常量逐字相同，改这里等于改全站口径，慎动）
const (
	defaultPlanBaseUnit             = 0.20561
	defaultPlanBaseUnitBalanced     = 0.15416
	defaultPlanBaseUnitBalancedLite = 0.17879
	defaultPlanTierMult1            = 0.400
	defaultPlanTierMult2            = 0.410
	defaultPlanTierMult4            = 0.466
	defaultPlanTierMult8            = 0.477
	defaultPlanCacheHit             = 0.92
	defaultPlanOutputRatio          = 0.01
	defaultPlanBillPerRaw           = 1.0
	defaultPlanCustomMinFen         = 100
	defaultPlanCustomMaxFen         = 5000000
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

// PlanParams 额度包计算参数快照（不可变，读一次用到底）
type PlanParams struct {
	BaseUnit             float64
	BaseUnitBalanced     float64
	BaseUnitBalancedLite float64
	TierMult1            float64
	TierMult2            float64
	TierMult4            float64
	TierMult8            float64
	CacheHit             float64
	OutputRatio          float64
	BillPerRaw           float64
	CustomMinFen         int
	CustomMaxFen         int
	// CacheDivisor 缓存命中 token 计入额度时的除数（1 = 全额计入）
	CacheDivisor int
	// PeakShareOverride 峰时占比覆盖；<0 表示按 billingPeakHours 自动推算
	PeakShareOverride float64
	// 锚模型峰谷价：跨模型倍率 = 该模型挂牌价 ÷ 锚模型同项价格。
	// 改它们会让所有非锚模型的包额度消耗速度整体变化。
	AnchorPeakCached    float64
	AnchorPeakInput     float64
	AnchorPeakOutput    float64
	AnchorOffpeakCached float64
	AnchorOffpeakInput  float64
	AnchorOffpeakOutput float64
}

// DefaultPlanParams 出厂默认参数
func DefaultPlanParams() PlanParams {
	return PlanParams{
		BaseUnit:             defaultPlanBaseUnit,
		BaseUnitBalanced:     defaultPlanBaseUnitBalanced,
		BaseUnitBalancedLite: defaultPlanBaseUnitBalancedLite,
		TierMult1:            defaultPlanTierMult1,
		TierMult2:            defaultPlanTierMult2,
		TierMult4:            defaultPlanTierMult4,
		TierMult8:            defaultPlanTierMult8,
		CacheHit:             defaultPlanCacheHit,
		OutputRatio:          defaultPlanOutputRatio,
		BillPerRaw:           defaultPlanBillPerRaw,
		CustomMinFen:         defaultPlanCustomMinFen,
		CustomMaxFen:         defaultPlanCustomMaxFen,
		CacheDivisor:         defaultPlanCacheDivisor,
		PeakShareOverride:    defaultPlanPeakShareOverride,
		AnchorPeakCached:     defaultPlanAnchorPeakCached,
		AnchorPeakInput:      defaultPlanAnchorPeakInput,
		AnchorPeakOutput:     defaultPlanAnchorPeakOutput,
		AnchorOffpeakCached:  defaultPlanAnchorOffpeakCached,
		AnchorOffpeakInput:   defaultPlanAnchorOffpeakInput,
		AnchorOffpeakOutput:  defaultPlanAnchorOffpeakOutput,
	}
}

// TierMultiplier 某档位的包倍率（未知档位按中级 0.410，与历史兜底一致）
func (p PlanParams) TierMultiplier(tierMask int) float64 {
	switch tierMask {
	case 1:
		return p.TierMult1
	case 2:
		return p.TierMult2
	case 4:
		return p.TierMult4
	case 8:
		return p.TierMult8
	}
	return p.TierMult2
}

// TierMultiplierMap 四档倍率的只读副本（供下发 JSON）
//
// 返回副本而不是直接暴露内部值：调用方拿到后若就地修改，会静默改变
// 所有后续的额度换算，而这类 bug 极难从现象反推。
func (p PlanParams) TierMultiplierMap() map[int]float64 {
	return map[int]float64{1: p.TierMult1, 2: p.TierMult2, 4: p.TierMult4, 8: p.TierMult8}
}

// BaseUnitByVersion 按版本与档位取标定基准
//
// 「均衡版在初级/中级用 lite 基准、在高级/最高用均衡基准」是一个产品决策，
// 收在这一处：后台换算器、自定义包、商品重算、下发接口都调它。
func (p PlanParams) BaseUnitByVersion(version string, tierMask int) float64 {
	if version != "50" {
		return p.BaseUnit
	}
	if tierMask == 1 || tierMask == 2 {
		return p.BaseUnitBalancedLite
	}
	return p.BaseUnitBalanced
}

// Map 参数快照转 map（字段名即后台页面与前端换算的契约）
//
// 只在一处拼这张表：键名写错的表现是「后台显示的值与算额度用的值不同」，
// 那种偏差不会报错，只能靠一处定义来消灭。
func (p PlanParams) Map() map[string]any {
	// 键名与 settings 键**完全一致**（都带 plan_ 前缀）：后台字段清单里的
	// f.key 就是设置键，values/defaults 必须能用同一个键直接索引。
	// 早期这里用短键（base_unit），结果前端按 f.key 取默认值全部得到
	// undefined——输入框旁边显示「出厂默认：未下发」，且「恢复出厂默认」
	// 按钮什么都不填。这种错不报错，只能靠同键名消除。
	return map[string]any{
		SettingKeyPlanBaseUnit:             p.BaseUnit,
		SettingKeyPlanBaseUnitBalanced:     p.BaseUnitBalanced,
		SettingKeyPlanBaseUnitBalancedLite: p.BaseUnitBalancedLite,
		SettingKeyPlanTierMult1:            p.TierMult1,
		SettingKeyPlanTierMult2:            p.TierMult2,
		SettingKeyPlanTierMult4:            p.TierMult4,
		SettingKeyPlanTierMult8:            p.TierMult8,
		SettingKeyPlanCacheHit:             p.CacheHit,
		SettingKeyPlanOutputRatio:          p.OutputRatio,
		SettingKeyPlanBillPerRaw:           p.BillPerRaw,
		SettingKeyPlanCustomMinFen:         p.CustomMinFen,
		SettingKeyPlanCustomMaxFen:         p.CustomMaxFen,
		SettingKeyPlanCacheDivisor:         p.CacheDivisor,
		SettingKeyPlanPeakShareOverride:    p.PeakShareOverride,
		SettingKeyPlanAnchorPeakCached:     p.AnchorPeakCached,
		SettingKeyPlanAnchorPeakInput:      p.AnchorPeakInput,
		SettingKeyPlanAnchorPeakOutput:     p.AnchorPeakOutput,
		SettingKeyPlanAnchorOffpeakCached:  p.AnchorOffpeakCached,
		SettingKeyPlanAnchorOffpeakInput:   p.AnchorOffpeakInput,
		SettingKeyPlanAnchorOffpeakOutput:  p.AnchorOffpeakOutput,
	}
}

// FormatFloatFixed 定点格式化（导出给后台设置页拼设置值文本用）
//
// 与内部 formatFloatFixed 同一实现：后台把参数写成设置文本、以及把金额
// 格式化成页面文案，必须是同一套取整规则，否则会出现「保存 0.400、
// 重新打开显示 0.399」这种自相矛盾。
func FormatFloatFixed(v float64, dec int) string { return formatFloatFixed(v, dec) }

// InvalidatePlanParams 让参数快照立即失效
//
// 写设置后必须调用：settings 的进程内缓存只覆盖单个键，
// 而 planparams 是把 13 个键聚合成一份快照的缓存，
// 不单独删的话管理员保存后要等 5 秒才看到新值。
func (a *App) InvalidatePlanParams() {
	if a == nil || a.l1 == nil {
		return
	}
	a.l1.del("planparams")
}
