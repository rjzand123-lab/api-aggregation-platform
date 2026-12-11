// 参数快照的读取与校验（2026-12-11）。
//
// 从 planparams.go 拆出（那个文件加完读取逻辑后 254 行，超 240 死线）。
// 拆的依据是职责：那边定义「有哪些参数、出厂默认值多少」，
// 本文件回答「现在生效的值是多少、脏值怎么办」。
//
// 两者改动频率不同：加一个参数要动那边的结构体与默认值，几乎不动本文件；
// 调整校验范围只动本文件，不碰对外契约。
package app

import "time"

// PlanParams 当前生效的参数快照
//
// 5 秒进程内缓存，键 planparams：热路径（自定义包反算最多 1000 次循环）
// 每次都读 13 个设置键会把 l1 打满，而参数变更本身就是低频操作。
// 写入侧（SettingPut）会主动删掉这个键，管理员保存后本实例立即生效。
func (a *App) PlanParams() PlanParams {
	if a == nil || a.l1 == nil {
		return DefaultPlanParams()
	}
	if v, ok := a.l1.get("planparams"); ok {
		if p, ok := v.(PlanParams); ok {
			return p
		}
	}
	p := a.readPlanParams()
	a.l1.set("planparams", p, 5*time.Second)
	return p
}

// readPlanParams 逐项读设置并校验钳制
//
// 校验原则：**任何一项不合法就回落该字段的出厂默认值**，而不是整份拒绝。
// 一项填错不该让其它 12 项也跟着失效；而回落到已知安全值保证「最坏情况
// 是维持原样」，不会出现 0 基准算出无穷额度、负倍率倒赚额度。
func (a *App) readPlanParams() PlanParams {
	d := DefaultPlanParams()
	p := PlanParams{
		BaseUnit:             a.planFloat(SettingKeyPlanBaseUnit, d.BaseUnit, 0.0001, 100),
		BaseUnitBalanced:     a.planFloat(SettingKeyPlanBaseUnitBalanced, d.BaseUnitBalanced, 0.0001, 100),
		BaseUnitBalancedLite: a.planFloat(SettingKeyPlanBaseUnitBalancedLite, d.BaseUnitBalancedLite, 0.0001, 100),
		BaseUnitValley:       a.planFloat(SettingKeyPlanBaseUnitValley, d.BaseUnitValley, 0.0001, 100),
		TierMult1:            a.planFloat(SettingKeyPlanTierMult1, d.TierMult1, 0.0001, 100),
		TierMult2:            a.planFloat(SettingKeyPlanTierMult2, d.TierMult2, 0.0001, 100),
		TierMult4:            a.planFloat(SettingKeyPlanTierMult4, d.TierMult4, 0.0001, 100),
		TierMult8:            a.planFloat(SettingKeyPlanTierMult8, d.TierMult8, 0.0001, 100),
		CacheHit:             a.planFloat(SettingKeyPlanCacheHit, d.CacheHit, 0, 0.999),
		OutputRatio:          a.planFloat(SettingKeyPlanOutputRatio, d.OutputRatio, 0, 0.999),
		BillPerRaw:           a.planFloat(SettingKeyPlanBillPerRaw, d.BillPerRaw, 0.0001, 100),
		CustomMinFen:         a.SettingInt(SettingKeyPlanCustomMinFen, d.CustomMinFen),
		CustomMaxFen:         a.SettingInt(SettingKeyPlanCustomMaxFen, d.CustomMaxFen),
		CacheDivisor:         a.SettingInt(SettingKeyPlanCacheDivisor, d.CacheDivisor),
		PeakShareOverride:    a.planFloat(SettingKeyPlanPeakShareOverride, d.PeakShareOverride, -1, 1),
		AnchorPeakCached:     a.planFloat(SettingKeyPlanAnchorPeakCached, d.AnchorPeakCached, 0.000001, 1000),
		AnchorPeakInput:      a.planFloat(SettingKeyPlanAnchorPeakInput, d.AnchorPeakInput, 0.000001, 1000),
		AnchorPeakOutput:     a.planFloat(SettingKeyPlanAnchorPeakOutput, d.AnchorPeakOutput, 0.000001, 1000),
		AnchorOffpeakCached:  a.planFloat(SettingKeyPlanAnchorOffpeakCached, d.AnchorOffpeakCached, 0.000001, 1000),
		AnchorOffpeakInput:   a.planFloat(SettingKeyPlanAnchorOffpeakInput, d.AnchorOffpeakInput, 0.000001, 1000),
		AnchorOffpeakOutput:  a.planFloat(SettingKeyPlanAnchorOffpeakOutput, d.AnchorOffpeakOutput, 0.000001, 1000),
	}
	// 缓存除数最小为 1：0 会导致除零 panic，负数会让额度越扣越多（倒赚）。
	if p.CacheDivisor < 1 || p.CacheDivisor > 1000 {
		p.CacheDivisor = d.CacheDivisor
	}
	// 命中率 + 输出占比必须 < 1，否则未命中占比被钳成 0，
	// 全部用量都按「缓存命中」的极低价折算——包会显得无限划算。
	if p.CacheHit+p.OutputRatio >= 1 {
		p.CacheHit, p.OutputRatio = d.CacheHit, d.OutputRatio
	}
	// 金额区间：下限至少 1 分，上限不超过 1 亿元，且下限必须小于上限。
	// 反过来会让「按金额购买」永远返回失败，而界面只会说「金额不合法」。
	if p.CustomMinFen < 1 {
		p.CustomMinFen = d.CustomMinFen
	}
	if p.CustomMaxFen > 100000000 {
		p.CustomMaxFen = 100000000
	}
	if p.CustomMaxFen <= p.CustomMinFen {
		p.CustomMinFen, p.CustomMaxFen = d.CustomMinFen, d.CustomMaxFen
	}
	return p
}

// planFloat 读一个浮点设置并夹到 [lo, hi]
//
// 空串 / 解析失败 / 越界一律回落 def。用 parseFloatLoose 而不是 strconv：
// 项目里所有从库/JSON 来的数值都走它，边界行为（半值、无科学计数法）
// 已由既有调用点锁定，这里换实现会让「0.20561」这类值解析结果不同。
func (a *App) planFloat(key string, def, lo, hi float64) float64 {
	raw := a.SettingGet(key, "")
	if raw == "" {
		return def
	}
	v := parseFloatLoose(raw)
	if v < lo || v > hi {
		return def
	}
	return v
}

// planParams 包级便捷入口（供没有 *App 的纯换算函数使用）
//
// 优先用全局 App（生产）；单测里没有全局 App（newProductTestApp 直接构造
// 结构体），此时回落到出厂默认值——测试断言的本来就是出厂口径。
func planParams() PlanParams {
	if a := Get(); a != nil {
		return a.PlanParams()
	}
	return DefaultPlanParams()
}
