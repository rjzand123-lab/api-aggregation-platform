// /v1/messages 绑定优先 + 账号层新会话判定（2026-12-09）
//
// ## 为什么是两个独立开关
//
// 详细决策记录已移入知识库与提交说明。
package app

const (
	// SettingMessagesBoundPriority /v1/messages 是否走绑定优先（"1" 开）
	SettingMessagesBoundPriority = "messages_bound_priority"
	// SettingAccountSessionGuard 账号层是否复查「新会话」（"1" 开）
	SettingAccountSessionGuard = "account_session_guard"
)

// MessagesBoundPriorityOn /v1/messages 绑定优先是否开启（默认关闭；新调度引擎启用时统一视为开）
func (a *App) MessagesBoundPriorityOn() bool {
	if a.DispatchEnabled() {
		return true
	}
	return a.SettingGet(SettingMessagesBoundPriority, "0") == "1"
}

// AccountSessionGuardOn 账号层新会话复查是否开启（默认关闭；新调度引擎启用时统一视为开）
func (a *App) AccountSessionGuardOn() bool {
	if a.DispatchEnabled() {
		return true
	}
	return a.SettingGet(SettingAccountSessionGuard, "0") == "1"
}

// boundKeyForRequest 账号层本次请求应锁定的绑定账号（0 = 不锁定）
//
// ## 为什么必须与选源层共用同一个判定
//
// 详细决策记录已移入知识库与提交说明。
func (a *App) boundKeyForRequest(route *SessionRoute, msgCount int) int {
	if !route.Valid() {
		return 0
	}
	if !a.AccountSessionGuardOn() {
		return route.KeyID
	}
	return a.BindForCurrentRequest(route, msgCount)
}
