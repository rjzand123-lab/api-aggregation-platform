// 本文件由 relaycron.go 按职责拆分而来（原文件超 200 行硬上限）。
package app

import (
	"log"
)

// RelayCronRun 执行一次反代账号调度（对齐 PHP relay_cron_run）
func (a *App) RelayCronRun() RelayCronSummary {
	sum := RelayCronSummary{}
	rows, err := a.DB.Query(
		`SELECT id, protocol FROM api_sources
		 WHERE user_id IS NULL AND status = 1 AND protocol IN (` + relayAccountProtocolSQL + `)
		 ORDER BY id ASC`)
	if err != nil {
		return sum
	}
	var sources []struct {
		ID       int
		Protocol string
	}
	for _, r := range rows {
		sources = append(sources, struct {
			ID       int
			Protocol string
		}{
			ID: intOf(r, "id"), Protocol: strOf(r, "protocol"),
		})
	}

	now := a.Now()
	today := now.Format("2006-01-02")

	// 账号维度去重：同一账号配了多把密钥只处理一次
	seen := map[string]bool{}

	var creditTasks []creditTask
	var checkinTasks []checkinTask

	// 积分刷新间隔（秒）：本轮统一取值，避免循环内反复读 settings
	creditsTTL := a.RelayCreditsTTLSeconds()

	for _, src := range sources {
		for _, acc := range a.RelayAccountKeys(src.ID, src.Protocol) {
			once := itoa(acc.SourceID) + "|" + acc.AccountKey
			if seen[once] {
				continue
			}
			seen[once] = true
			sum.Accounts++

			st := a.RelayStateGet(acc.SourceID, acc.AccountKey)

			// 首次发现该账号：默认开启全天随机签到
			if st.Protocol == "" {
				next := RelayScheduleNext(now.Unix(), "00:00", "23:59", a.Loc())
				_ = a.RelayStateUpsert(acc.SourceID, acc.AccountKey, map[string]any{
					"protocol":        src.Protocol,
					"checkin_enabled": 1,
					"checkin_start":   "00:00",
					"checkin_end":     "23:59",
					"next_checkin_at": next,
				})
				st = a.RelayStateGet(acc.SourceID, acc.AccountKey)
			} else if st.Protocol != src.Protocol {
				_ = a.RelayStateUpsert(acc.SourceID, acc.AccountKey, map[string]any{
					"protocol": src.Protocol,
				})
			}

			// 积分刷新任务
			at := int64(0)
			if st.CreditsAt != nil {
				at = *st.CreditsAt
			}
			if at <= 0 || now.Unix()-at >= int64(creditsTTL) {
				creditTasks = append(creditTasks, creditTask{
					sid: acc.SourceID, at: at, keyID: acc.KeyID,
					protocol: acc.Protocol, key: acc.AccountKey, plain: acc.Plain,
				})
			}

			// 到点签到任务
			if st.CheckinEnabled == 1 && st.NextCheckinAt != nil &&
				*st.NextCheckinAt > 0 && *st.NextCheckinAt <= now.Unix() &&
				st.LastCheckinDate != today {
				checkinTasks = append(checkinTasks, checkinTask{
					sid: acc.SourceID, next: *st.NextCheckinAt, keyID: acc.KeyID,
					protocol: acc.Protocol, key: acc.AccountKey, plain: acc.Plain,
					start: st.CheckinStart, end: st.CheckinEnd,
				})
			}
		}
	}

	// 积分：按上次刷新时间排序，取前 2（最久未刷新的优先）
	sortCreditTasks(creditTasks)
	for i := 0; i < len(creditTasks) && i < RelayCreditsPerRun; i++ {
		t := creditTasks[i]
		r := a.RelayAccountCredits(t.protocol, t.plain, t.keyID)
		if r.OK {
			// 只带非 nil 的字段：Total/Consumed/Ratio 是指针，某些渠道（Trae）
			// 只返回 remain。把 nil 指针塞进 map 会被拼成字面量 '<nil>'，
			// MySQL 报 error 1366 Incorrect decimal value 整条 UPDATE 失败。
			cv := map[string]any{"remain": r.Remain}
			if r.Total != nil {
				cv["total"] = *r.Total
			}
			if r.Consumed != nil {
				cv["consumed"] = *r.Consumed
			}
			if r.Ratio != nil {
				cv["ratio"] = *r.Ratio
			}
			// 套餐明细一并缓存：后台列表与弹窗都读这份缓存，缺了它
			// 就只能显示合计数字（WorkBuddy 明明有多个套餐）
			if len(r.Packages) > 0 {
				cv["packages"] = r.Packages
			}
			// 不再丢弃写库错误：失败要计入 Failed，否则日志报「成功」而库里没变
			if e := a.RelayStateSaveCredits(t.sid, t.key, cv, ""); e != nil {
				log.Printf("积分保存失败 sid=%d: %v", t.sid, e)
				sum.CreditsFailed++
				continue
			}
			sum.Credits++
		} else {
			_ = a.RelayStateSaveCredits(t.sid, t.key, nil, r.Error)
			sum.CreditsFailed++
		}
	}

	// 签到：按下次时间排序，取前 3（最先到的优先）
	sortCheckinTasks(checkinTasks)
	for i := 0; i < len(checkinTasks) && i < RelayCheckinPerRun; i++ {
		t := checkinTasks[i]
		r := a.RelayAccountCheckin(t.protocol, t.plain, t.keyID)

		// 已了结 → 下一个自然日窗口内随机；失败 → 今天窗口内 30 分钟后重试
		settled := r.State == "claimed" || r.State == "already" ||
			r.State == "unsupported" || r.State == "disabled"
		var next int64
		if settled {
			next = RelayScheduleNext(now.Unix()+86400, t.start, t.end, a.Loc())
		} else {
			next = RelayScheduleRetry(now.Unix(), t.start, t.end, a.Loc())
		}
		_ = a.RelayStateSaveCheckin(t.sid, t.key, r.State, r.Message, &next)

		if r.State == "claimed" || r.State == "already" {
			sum.Checkin++
			// 签到可能刚发放积分：立刻刷新，让账号旁边的数字当场恢复
			cr := a.RelayAccountCredits(t.protocol, t.plain, t.keyID)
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
			}
		} else {
			sum.CheckinFailed++
		}
	}
	return sum
}
