// 节假日日期表的读写（管理员维护 settings.billing_holidays）。
//
// 从 holiday.go 拆出（该文件原 224 行，混了「折扣判定」与「配置读写」两个职责）。
// 拆分依据：本文件只负责「把管理员填的日期表校验、规范化、落库并失效缓存」，
// holiday.go 只负责「用这张表判定本次调用是否打折」——读配置与用配置分开。
package app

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
