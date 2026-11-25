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

	r := s.App.RelayAccountCheckin(protocol, acc.Plain, acc.KeyID)
	settled := r.State == "claimed" || r.State == "already" ||
		r.State == "unsupported" || r.State == "disabled"
	var next int64
	if settled {
		next = app.RelayScheduleNext(now+86400, startT, endT, s.App.Loc())
	} else {
		next = app.RelayScheduleNext(now, startT, endT, s.App.Loc())
	}
	if err := s.App.RelayStateSaveCheckin(sid, key, r.State, r.Message, &next); err != nil {
		log.Printf("relay_checkin_all: 保存签到状态失败 source=%d key=%s: %v", sid, key, err)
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

	return map[string]any{
		"account_key": key,
		"state":       r.State,
		"message":     r.Message,
		"next_at":     next,
		// 签到时间要回给前端：弹窗里每行「最近签到时间」靠它即时刷新。
		// 只回 state/message 时，一键签到后行内时间仍是打开弹窗时的旧值
		// （新账号甚至一直是空白），看起来就像「签到没生效」。
		"last_at":   now,
		"last_date": time.Unix(now, 0).In(s.App.Loc()).Format("2006-01-02"),
		"credits":   creditDoc,
	}
}
