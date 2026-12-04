// 节假日空闲时段半价（2026-11-27）。
//
// 需求原话：「仅限国庆以及春节这两种。是在他的空闲时段的价格去乘以 0.5，
// 那个时间段其实也算是节假日，也是属于空闲状态。」
//
// 拆开看是两条：
//
//	① 适用范围 —— **只有国庆、春节**两个法定长假，其他节假日（元旦、
//	   清明、五一、端午、中秋）不打这个折。
//	② 生效时刻 —— 在这两个假期的**空闲时段**（非高峰），
//	   把当时的单价再乘 0.5。
//
// 为什么「再乘 0.5」而不是「改成 0.5×峰价」：现有峰谷体系里，
// 谷时单价由各源自己配置（price_rules.*_price_offpeak）。需求明确说
// 「在他的空闲时段的价格去乘以 0.5」——即在源自己配的谷价基础上再打五折，
// 而不是忽略源配置统一按峰价半价。这两者对配了谷价的源结果完全不同。
//
// 开关（settings）：holiday_half_off
//
//	deepseek（默认）—— 只有 DeepSeek 系模型享受
//	all            —— 全站所有模型享受
//
// 默认 deepseek 的理由：这个折扣本质是「对齐 DeepSeek 官方的节假日优惠」，
// 其他厂商没有对应政策，全站默认会直接吃掉平台利润。
package app

import (
	"strings"
	"time"
)

// 设置键与取值
const (
	// SettingHolidayHalfOff 节假日半价开关
	SettingHolidayHalfOff = "holiday_half_off"
	// HolidayHalfOffDeepSeek 仅 DeepSeek 模型（默认）
	HolidayHalfOffDeepSeek = "deepseek"
	// HolidayHalfOffAll 全站所有模型
	HolidayHalfOffAll = "all"
	// HolidayHalfOffOff 关闭该功能
	HolidayHalfOffOff = "off"

	// holidayHalfFactor 节假日空闲时段的折扣系数
	holidayHalfFactor = 0.5
)

// holidayHalfOffMode 读取当前模式（缺省/脏值一律按 deepseek 处理）
//
// 为什么脏值回落 deepseek 而不是 all：这个折扣直接减收入，
// 出错方向必须是「少打折」而不是「全站打折」。
func (a *App) holidayHalfOffMode() string {
	switch v := strings.TrimSpace(a.SettingGet(SettingHolidayHalfOff, "")); v {
	case HolidayHalfOffAll:
		return HolidayHalfOffAll
	case HolidayHalfOffOff:
		return HolidayHalfOffOff
	default:
		return HolidayHalfOffDeepSeek
	}
}

// IsSpringFestivalOrNationalDay 判断日期是否落在春节或国庆假期内
//
// 判定来源（按可靠性排序）：
//
//	① 国庆：公历固定 10-01 ~ 10-07，可直接判月日
//	② 春节：农历节日，公历日期每年不同（1月21日 ~ 2月20日之间浮动），
//	   **无法用固定月日表达**，只能查管理员维护的节假日表
//	   （settings.billing_holidays，已有机制）
//
// 为什么春节不做公历兜底：曾考虑用「2月1日~2月20日」这类宽区间兜底，
// 但那会把大量非假期日期算进折扣——平台白亏钱，且用户无从察觉。
// 「宁可漏判」在这里是正确的取舍：漏判只是少给折扣（平台不亏），
// 误判是真金白银的损失。因此春节**只认管理员标注的日期**。
//
// 运维含义：每年春节前，管理员需在后台节假日表里补上当年的春节假期日期。
// 漏补的后果是当年春节没有半价优惠，而不是错打折。
func (a *App) IsSpringFestivalOrNationalDay(t time.Time) bool {
	// 国庆：固定月日区间（法定假期 10-01 ~ 10-07）
	md := t.Format("01-02")
	if md >= "10-01" && md <= "10-07" {
		return true
	}

	// 春节：只认管理员维护的节假日表，且限定在春节可能出现的公历窗口内。
	//
	// 为什么要加窗口限制：billing_holidays 里也可能配了元旦、清明、五一等
	// 其它节假日，而需求明确「仅限国庆以及春节」——不加窗口会把其它
	// 节假日也一起打折。窗口取 01-15 ~ 03-05，覆盖春节的极端浮动范围
	// （最早 1月21日、最晚 2月20日），留足余量。
	if md < "01-15" || md > "03-05" {
		return false
	}
	return a.BillingHolidays()[t.Format("2006-01-02")]
}

// HolidayHalfApplies 本次调用是否适用节假日半价
//
// 三个条件同时成立才打折：
//
//	① 开关开启（非 off）
//	② 当前处于空闲时段（非高峰）——高峰时段不打折
//	③ 日期落在国庆或春节假期内
//	④ 模型符合开关范围（deepseek 模式下必须是 DeepSeek 系）
func (a *App) HolidayHalfApplies(ts *time.Time, model string) bool {
	mode := a.holidayHalfOffMode()
	if mode == HolidayHalfOffOff {
		return false
	}

	var t time.Time
	if ts == nil {
		t = time.Now()
	} else {
		t = *ts
	}
	t = t.In(a.locOrUTC())

	// 高峰时段不适用：需求说的是「空闲时段的价格再乘 0.5」
	if a.BillingIsPeak(&t) {
		return false
	}

	if !a.IsSpringFestivalOrNationalDay(t) {
		return false
	}

	// 范围：仅 DeepSeek 或全站
	if mode == HolidayHalfOffAll {
		return true
	}
	return IsDeepSeekModel(model)
}

// IsDeepSeekModel 模型名是否属于 DeepSeek 系
//
// 用大小写不敏感的子串判断而非精确列表：模型名带各种后缀/前缀
// （deepseek-flash、deepseek-v4-pro、deepseek/deepseek-chat 等），
// 精确匹配会漏。宁可宽一点——这是「给折扣」的判定，
// 放宽的后果是多打一个折，而不是错收钱。
func IsDeepSeekModel(model string) bool {
	return strings.Contains(strings.ToLower(model), "deepseek")
}

// ApplyHolidayHalf 在单价上应用节假日半价
//
// 返回打折后的价格。只在 HolidayHalfApplies 为真时调用。
//
// 为什么单独一个函数而不是内联：三处单价（input/output/cached）
// 都要乘同一个系数，内联会让调用点重复三次且容易漏掉某一项。
func ApplyHolidayHalf(v float64) float64 {
	if v <= 0 {
		return v // 0 价不打折（保持「免费」语义）
	}
	return v * holidayHalfFactor
}

// BillingHolidaysRaw 读原始节假日配置文本（供管理端回显编辑）
//
// 与 BillingHolidays 的区别：那个返回解析后的集合（用于判定），
// 这个返回原文（用于在文本框里编辑）——解析后再序列化会丢格式，
// 管理员改一个字就要重排整行，体验很差。
func (a *App) BillingHolidaysRaw() string {
	return a.SettingGet("billing_holidays", "")
}

// SettingPutHolidays 保存节假日日期表（校验后入库）
//
// 返回空串表示成功，否则返回可展示的错误文案。
//
// 校验：逗号/空白分隔的 YYYY-MM-DD，非法项**整批拒绝**而不是静默丢弃——
// 静默丢弃会让管理员以为「存进去了」，实际某个日期因手误没生效，
// 表现为「明明配了春节却没打折」，极难排查。
//
// 去重并统一用逗号重排：避免「2026-02-17, 2026-02-17」这类重复项，
// 也让库里的值始终是规范格式（BillingHolidays 的解析不依赖格式，
// 但规范值便于人工排查）。
func (a *App) SettingPutHolidays(text string) string {
	seen := map[string]bool{}
	ordered := make([]string, 0, 16)
	for _, d := range splitAny(text, " \t\r\n,，") {
		if d == "" {
			continue
		}
		if !validDate(d) {
			return "日期格式错误：" + d + "（须为 YYYY-MM-DD）"
		}
		if seen[d] {
			continue
		}
		seen[d] = true
		ordered = append(ordered, d)
	}
	// 排序后入库：便于人工核对「这一年填了哪几天」
	sortStrings(ordered)
	if err := a.SettingPut("billing_holidays", joinComma(ordered)); err != nil {
		return "保存失败"
	}
	// 清掉 L1 缓存：不清的话最长 60 秒内仍按旧表判定，
	// 管理员会以为「改了不生效」（本项目反复踩过的坑）
	a.l1.del("billing_holidays")
	return ""
}

// sortStrings 原地插入排序（日期表通常十几项，不值得引入 sort 依赖）
func sortStrings(s []string) {
	for i := 1; i < len(s); i++ {
		for j := i; j > 0 && s[j] < s[j-1]; j-- {
			s[j], s[j-1] = s[j-1], s[j]
		}
	}
}

// joinComma 用逗号连接
func joinComma(s []string) string {
	out := ""
	for i, v := range s {
		if i > 0 {
			out += ","
		}
		out += v
	}
	return out
}