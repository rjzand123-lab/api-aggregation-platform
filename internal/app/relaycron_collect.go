// 本文件承接 RelayCronRun 的「选源 + 入队」阶段。
//
// 抽出来的原因：入队条件里混着两条容易踩坑的规则——
// 「源停用只跳过积分、不跳过签到」和「账号维度去重」，
// 它们需要有名字的上下文才能读懂，塞在主流程里只会被当成循环细节。
package app

import "time"

// relayCronTasks 一轮调度收集到的两类任务
type relayCronTasks struct {
	credits  []creditTask
	checkins []checkinTask
}

// relayCronCollectTasks 遍历所有源与账号，产出本轮要执行的积分/签到任务
//
// 账号数在这里累加进 sum（账号维度去重：同一账号配了多把密钥只处理一次）。
func (a *App) relayCronCollectTasks(sum *RelayCronSummary, sources []relayCronSource, now time.Time, today string) relayCronTasks {
	// 账号维度去重：同一账号配了多把密钥只处理一次
	seen := map[string]bool{}

	var tasks relayCronTasks

	// 积分刷新间隔（秒）：本轮统一取值，避免循环内反复读 settings
	creditsTTL := a.RelayCreditsTTLSeconds()
	// 2026-12-19 审查修复：签到总开关关闭时，不再按账号级开关入队签到
	globalCheckin := a.CheckinEnabled()

	for _, src := range sources {
		// 源已停用：只跳过**积分刷新**，签到照做。
		//
		// 为什么区别对待：积分刷新是为了让后台显示「这号还剩多少」，
		// 停用的源不再接流量，余额数字不急着更新（省上游请求）；
		// 而签到是**收益动作**，停了就是真金白银的损失。
		srcActive := src.Status == 1
		// 账号停用（enabled=0）同样只跳过积分刷新：不再接转发流量，
		// 但签到收益不能丢，否则停用的账号永远领不到每日奖励。
		for _, acc := range a.RelayAccountKeysAll(src.ID, src.Protocol) {
			once := Itoa(acc.SourceID) + "|" + acc.AccountKey
			if seen[once] {
				continue
			}
			seen[once] = true
			sum.Accounts++

			st := a.relayCronSyncAccountState(acc, src.Protocol, now)

			// 积分刷新任务（源停用时跳过：不再接流量，余额不急着更新）
			at := int64(0)
			if st.CreditsAt != nil {
				at = *st.CreditsAt
			}
			if srcActive && acc.KeyEnabled && (at <= 0 || now.Unix()-at >= int64(creditsTTL)) {
				tasks.credits = append(tasks.credits, creditTask{
					sid: acc.SourceID, at: at, keyID: acc.KeyID,
					protocol: acc.Protocol, key: acc.AccountKey, plain: acc.Plain,
				})
			}

			// 到点签到任务（**不看源 status**：签到是收益动作，停用源也该继续领）
			if globalCheckin && st.CheckinEnabled == 1 && st.NextCheckinAt != nil &&
				*st.NextCheckinAt > 0 && *st.NextCheckinAt <= now.Unix() &&
				st.LastCheckinDate != today {
				tasks.checkins = append(tasks.checkins, checkinTask{
					sid: acc.SourceID, next: *st.NextCheckinAt, keyID: acc.KeyID,
					protocol: acc.Protocol, key: acc.AccountKey, plain: acc.Plain,
					start: st.CheckinStart, end: st.CheckinEnd,
				})
			}
		}
	}
	return tasks
}
