// /v1/messages 绑定优先 + 账号层新会话判定（2026-12-09）
//
// ## 为什么是两个独立开关
//
// 两者改的是**不同层的调度结果**，必须能分别回滚（设计文档 §6 回滚第 2 条）：
//
//   - messages_bound_priority：/v1/messages 原来先选源再算身份，
//     选源阶段根本没有绑定可读（设计 §1.4）。打开后身份提前，
//     并在普通选源之前插入绑定优先分支（§3.4）。
//   - account_session_guard：原来 failover_keys.go 只要绑定属于当前源
//     就直接锁 KeyID，不再复查「消息数回退」（§1.6）。打开后账号层
//     与选源层共用同一个判定。
//
// 合成一个开关会让「只想修 messages 选源」的人被迫接受账号层行为变化，
// 回滚时也无法只退一半。
//
// 两个开关都默认关闭；关闭时不读任何新状态、不改任何选源顺序。
package app

const (
	// SettingMessagesBoundPriority /v1/messages 是否走绑定优先（"1" 开）
	SettingMessagesBoundPriority = "messages_bound_priority"
	// SettingAccountSessionGuard 账号层是否复查「新会话」（"1" 开）
	SettingAccountSessionGuard = "account_session_guard"
)

// MessagesBoundPriorityOn /v1/messages 绑定优先是否开启（默认关闭）
func (a *App) MessagesBoundPriorityOn() bool {
	return a.SettingGet(SettingMessagesBoundPriority, "0") == "1"
}

// AccountSessionGuardOn 账号层新会话复查是否开启（默认关闭）
func (a *App) AccountSessionGuardOn() bool {
	return a.SettingGet(SettingAccountSessionGuard, "0") == "1"
}

// boundKeyForRequest 账号层本次请求应锁定的绑定账号（0 = 不锁定）
//
// ## 为什么必须与选源层共用同一个判定
//
// 选源层（sessionroute_resolve.go）与切源判定（failover_bindctx.go）
// 都复查 ShouldTreatAsNewSession；改造前账号层没有复查，于是会出现
// 「选源层判新会话、账号层仍锁旧账号」的假修复（设计 §1.6）。
//
// 这里复用 BindForCurrentRequest（它内部就是 ShouldTreatAsNewSession），
// **不新写第二份判断**：两处口径一旦分叉，同一条请求会在两层得到相反结论。
//
// 开关关闭时保持改造前行为：只要绑定属于当前源就直接用 KeyID。
func (a *App) boundKeyForRequest(route *SessionRoute, msgCount int) int {
	if !route.Valid() {
		return 0
	}
	if !a.AccountSessionGuardOn() {
		return route.KeyID
	}
	return a.BindForCurrentRequest(route, msgCount)
}
