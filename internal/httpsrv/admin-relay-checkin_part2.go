// 本文件由 admin-relay-checkin.go 按职责拆分而来（原文件超 200 行硬上限）。
package httpsrv

import (
	"aiapigo/internal/app"
	"log"
	"time"
)

// relayCheckinOne 对单个账号执行一次签到 + 积分刷新，返回该账号的结果项
//
// 从 adminRelayCheckinAll 的循环体抽出（原函数 113 行，超 50 行硬上限）。
// 同一账号可能配了多把密钥（主/备），调用方负责用 seen 去重。
//
// 与 cron 的差异：手动「一键签到」是用户明确要求「现在就签」，所以**不走
// RelayCheckinClaim 抢占**——否则另一进程刚签完，用户点按钮会毫无反应。
// 但仍要先看状态：今天已了结时直接回报 already，避免无谓地重复打上游。
func (s *Server) relayCheckinOne(sid int, protocol string, acc app.RelayAccountInfo, now int64) map[string]any {
	key := acc.AccountKey
	st := s.App.RelayStateGet(sid, key)
	startT, endT := "00:00", "23:59"
	if st.CheckinStart != "" {
		startT = st.CheckinStart
	}
	if st.CheckinEnd != "" {
		endT = st.CheckinEnd
	}

	var r app.RelayCheckinResult
	// 今天已了结（可能是本进程或备用站签的）：如实回报，不再打上游。
	// 备用站与本站共用同一张表，它的签到结果在这里同样可见。
	if st.LastCheckinDate == time.Unix(now, 0).In(s.App.Loc()).Format("2006-01-02") &&
		app.RelayCheckinSettled(st.LastCheckinState) {
		r = app.RelayCheckinResult{
			State:   st.LastCheckinState,
			Message: "今天已经签到过了（" + st.LastCheckinMsg + "）",
		}
	} else {
		r = s.App.RelayAccountCheckin(protocol, acc.Plain, acc.KeyID)
	}
	settled := app.RelayCheckinSettled(r.State)
	var next int64
	if settled {
		next = app.RelayScheduleNextDay(now, startT, endT, s.App.Loc())
	} else {
		// 指数退避：按连续失败次数算下一次（见 relayschedule.go）。
		// 手工点签到同样要遵守，否则连点会一直撞 9074。
		next = app.RelayScheduleRetry(now, startT, endT, s.App.Loc(), st.CheckinFailures+1)
	}
	if err := s.App.RelayStateSaveCheckin(sid, key, r.State, r.Message, &next); err != nil {
		log.Printf("relay_checkin_all: 保存签到状态失败 source=%d key=%s: %v", sid, key, err)
	}

	// 回读连败次数：SaveCheckin 里已经 +1 或清零，直接读库拿到**落库后**的真值，
	// 不在这里重算——重算就得复制一份「什么算 settled」的判断，容易与存储层漂移。
	failures := 0
	if st2 := s.App.RelayStateGet(sid, key); st2.AccountKey != "" {
		failures = st2.CheckinFailures
	}

	// 只有「真的签到成功」才回写签到时刻；失败、以及「该账号没有签到活动」
	// 都不回写（详见 RelayCheckinSucceeded 的注释）。
	//
	// 这里刻意不用 settled：settled 含 unsupported/disabled（上游没有该活动），
	// 那是「今天不必再签」而不是「签成功了」。用它判断会让 Trae 这类
	// 返回 disabled 的账号在界面上显示成「今天已签到」的绿点。
	var lastAt, lastDate any
	if app.RelayCheckinSucceeded(r.State) {
		lastAt = now
		lastDate = time.Unix(now, 0).In(s.App.Loc()).Format("2006-01-02")
	}

	// 签到后顺手刷新积分，让「账号旁边」的数字当场更新；积分失败不影响签到结论
	cr := s.App.RelayAccountCredits(protocol, acc.Plain, acc.KeyID)
	creditDoc := map[string]any{
		"remain": nil, "total": nil, "consumed": nil,
		"ratio": nil, "at": now, "error": "",
	}
	if cr.OK {
		creditDoc["remain"] = cr.Remain
		creditDoc["total"] = cr.Total
		creditDoc["consumed"] = cr.Consumed
		creditDoc["ratio"] = cr.Ratio
		creditDoc["packages"] = cr.Packages
	} else {
		creditDoc["error"] = cr.Error
	}
	errMsg := ""
	if !cr.OK {
		errMsg = cr.Error
	}
	if err := s.App.RelayStateSaveCredits(sid, key, creditDoc, errMsg); err != nil {
		log.Printf("relay_checkin_all: 保存积分失败 source=%d key=%s: %v", sid, key, err)
	}
	if cr.OK {
		s.App.RelayCreditsClearQuotaLock(acc.KeyID, cr.Remain)
	}

	return map[string]any{
		"account_key": key,
		"state":       r.State,
		"message":     r.Message,
		"next_at":     next,
		// 签到时间要回给前端：弹窗里每行「最近签到时间」靠它即时刷新。
		// 只回 state/message 时，一键签到后行内时间仍是打开弹窗时的旧值
		// （新账号甚至一直是空白），看起来就像「签到没生效」。
		//
		// 但**失败时不能回 now**：前端只要看到时间戳>0 就打绿点「今天 HH:MM」，
		// 签到失败也会显示成「刚签过」，把失败伪装成成功。失败回 nil，
		// 让行内保留上次真实签到时间（前端 applyCheckin 对空值不覆盖）。
		"last_at":   lastAt,
		"last_date": lastDate,
		"credits":   creditDoc,
		// failures 连续失败次数：前端靠它显示「已连续失败 N 次」，
		// 让管理员一眼看出系统确实在重试（而不是只看到一条陈旧的失败文案）。
		"failures": failures,
	}
}
