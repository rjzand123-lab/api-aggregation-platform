// 用户概览页的「登录来源」字段（2026-12-11）。
//
// 从 userapi_part3.go 的 me 分支拆出：那个函数已经 240 行死线附近，
// 再塞四个字段就超了。拆出的依据是职责——本文件只回答
// 「这个人最近两次从哪儿登录」，与今日用量/额度/权限无关。
//
// 为什么四个字段要一起下发：
//
//	last_login_ip    本次登录 IP
//	prev_login_ip    上一次登录 IP（对比用）
//	last_login_at    本次登录时间（没有时间的 IP 无法判读）
//	login_ip_changed 后端算好的「是否换了地方」
//
// login_ip_changed 由后端算而不是前端比较：判空口径（首次登录不提示）
// 只应该有一处实现，否则前后端各写一份，改一处漏一处就会变成
// 「新用户一登录就看到异地登录警告」。
package httpsrv

import "aiapigo/internal/app"

// loginIPFields 概览页的登录来源字段
func loginIPFields(user map[string]any) map[string]any {
	return map[string]any{
		"last_login_ip":    strOf(user, "last_login_ip"),
		"prev_login_ip":    strOf(user, "prev_login_ip"),
		"last_login_at":    nullableStrValue(user, "last_login_at"),
		"login_ip_changed": app.LoginIPChanged(user),
	}
}
