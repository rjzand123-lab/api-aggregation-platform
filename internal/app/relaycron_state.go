// 本文件承接 RelayCronRun 的「账号状态行同步」阶段。
//
// 抽出来的原因：状态行初始化/纠偏是独立语义（首次发现 vs 每次同步），
// 混在主流程里会把「绝不覆盖用户开关」这条约束淹没在循环里。
package app

import "time"

// relayCronSyncAccountState 取账号状态行，首次发现时建行并返回最新状态
func (a *App) relayCronSyncAccountState(acc RelayAccountInfo, protocol string, now time.Time) RelayState {
	st := a.RelayStateGet(acc.SourceID, acc.AccountKey)

	// 首次发现该账号：默认开启全天随机签到
	//
	// 注意这里是「首次发现」而不是「每次同步」：状态行已存在时绝不覆盖
	// 用户的开关（st.Protocol != "" 走下面的 else 分支）。
	if st.Protocol == "" {
		next := RelayScheduleNext(now.Unix(), "00:00", "23:59", a.Loc())
		_ = a.RelayStateUpsert(acc.SourceID, acc.AccountKey, map[string]any{
			"protocol":        protocol,
			"checkin_enabled": 1,
			"checkin_start":   "00:00",
			"checkin_end":     "23:59",
			"next_checkin_at": next,
		})
		st = a.RelayStateGet(acc.SourceID, acc.AccountKey)
	} else if st.Protocol != protocol {
		_ = a.RelayStateUpsert(acc.SourceID, acc.AccountKey, map[string]any{
			"protocol": protocol,
		})
	}
	return st
}
