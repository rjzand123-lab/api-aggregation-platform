// 本文件承接 RelayCronRun 的「签到执行」阶段。
//
// 抽出来的原因：签到这段有三层相互独立的语义——跨进程抢占、失败退避、
// 签到后刷新积分。三层塞在一个循环里时，任何一层改错都看不出来。
package app

import "time"

// relayCronRunCheckins 执行本轮签到，最多 RelayCheckinPerRun 次
//
// 调用前 checkinTasks 必须已排序（最先到点的在前）。
// creditsLeft 是本轮剩余的积分预算：签到成功后刷新积分要占用它。
func (a *App) relayCronRunCheckins(sum *RelayCronSummary, checkinTasks []checkinTask, now time.Time, creditsLeft int) {
	for i := 0; i < len(checkinTasks) && i < RelayCheckinPerRun; i++ {
		t := checkinTasks[i]
		// 跨进程抢占：与备用站共用同一张表时，这里保证「同一账号今天只签一次」。
		// 入队条件在 Go 侧已判过一遍，但两个进程会同时判成「该签」，
		// 必须在库层面用原子 UPDATE 决出唯一赢家（见 RelayCheckinClaim）。
		if !a.RelayCheckinClaim(t.sid, t.key, now.Unix()) {
			continue
		}
		r := a.RelayAccountCheckin(t.protocol, t.plain, t.keyID)

		// 已了结 → 下一个自然日窗口内随机；
		// 失败 → 按**连续失败次数**指数退避（30s 起，30min 封顶）。
		//
		// 为什么不是固定 30 分钟：上游 9074「没抢到名额」往往几分钟内就能
		// 再抢，固定等半小时等于把当日窗口让给别人。详见 relayschedule.go。
		settled := RelayCheckinSettled(r.State)
		var next int64
		if settled {
			next = RelayScheduleNextDay(now.Unix(), t.start, t.end, a.Loc())
		} else {
			// 用**本次失败之前**的次数算退避：本次失败会被 SaveCheckin +1，
			// 若先写后算，第一次失败就会被当成第二次（起步 60s 而非 30s）。
			next = RelayScheduleRetry(now.Unix(), t.start, t.end, a.Loc(),
				a.relayCheckinFailures(t.sid, t.key)+1)
		}
		// 失败时 last_checkin_date 会被写成 NULL（见 RelayStateSaveCheckin），
		// 于是今天仍可重试——这正是「失败后退避重试」能生效的前提。
		_ = a.RelayStateSaveCheckin(t.sid, t.key, r.State, r.Message, &next)

		if r.State == "claimed" || r.State == "already" {
			sum.Checkin++
			// 签到可能刚发放积分：立刻刷新，让账号旁边的数字当场恢复。
			// 只有在本轮积分预算还有余量时才打，避免超出上游调用预算。
			if creditsLeft > 0 {
				cr := a.RelayAccountCredits(t.protocol, t.plain, t.keyID)
				creditsLeft--
				if cr.OK {
					cv := map[string]any{
						"remain":   cr.Remain,
						"total":    cr.Total,
						"consumed": cr.Consumed,
						"ratio":    cr.Ratio,
					}
					if len(cr.Packages) > 0 {
						cv["packages"] = cr.Packages
					}
					_ = a.RelayStateSaveCredits(t.sid, t.key, cv, "")
					a.RelayCreditsClearQuotaLock(t.keyID, cr.Remain)
				}
			}
		} else {
			sum.CheckinFailed++
		}
	}
}
