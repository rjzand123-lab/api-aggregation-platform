// 管理端反代签到路由：单账号签到配置、一键全签、自动签到计划读写。
//
// 从 adminrelayaccount.go 拆出（原文件超 200 行、原 adminRelayAccount 函数超 50 行硬上限）。
package httpsrv

import (
	"aiapigo/internal/app"
	"log"
	"net/http"
	"strings"
	"time"
)

// findRelayAccount 按 account_key 定位某个反代账号的密钥行（找不到返回 nil）
//
// 从原 adminrelayaccount.go 保留：签到/积分刷新都要先校验账号真实存在。
func (s *Server) findRelayAccount(sourceID int, accountKey string) map[string]any {
	src, err := s.App.DB.QueryRow("SELECT protocol FROM api_sources WHERE id = ?", sourceID)
	if err != nil || src == nil {
		return nil
	}
	protocol := strOf(src, "protocol")
	if !app.RelayAccountSupported(protocol) {
		return nil
	}
	// 停用账号也允许通过校验：签到不因停用而失效。
	for _, k := range s.App.SourceKeysAll(sourceID) {
		plain := s.App.KeyDecrypt(strOf(k, "key_value"))
		if plain == "" {
			continue
		}
		if app.RelayAccountKey(protocol, plain) == accountKey {
			return k
		}
	}
	return nil
}

// adminRelayCheckinSave 单账号签到开关保存
//
// ownerUID：调用方身份（0 = 管理端，可操作全局源；>0 = 用户端，只能操作自己的源）。
// 见 relay-owner.go 的越权说明——这个参数就是那道关卡。
func (s *Server) adminRelayCheckinSave(w http.ResponseWriter, r *http.Request, body map[string]any, ownerUID int) {
	sid := appInt(body, "source_id")
	accountKey := strings.TrimSpace(strOf(body, "account_key"))
	if sid <= 0 || accountKey == "" {
		apiErr(w, "缺少 source_id 或 account_key", 400)
		return
	}
	// 归属校验必须在任何读写之前
	if _, ok := s.relaySourceFor(sid, ownerUID); !ok {
		msg, code := relayErrNotFound()
		apiErr(w, msg, code)
		return
	}
	if s.findRelayAccount(sid, accountKey) == nil {
		apiErr(w, "账号不存在或该渠道不支持签到", 400)
		return
	}
	enabled := app.BoolToIntVal(body["enabled"]) == 1
	start := app.RelayScheduleTimeNorm(strOf(body, "start"))
	end := app.RelayScheduleTimeNorm(strOf(body, "end"))
	if start == "" || end == "" || app.RelayScheduleWindow(start, end) == nil {
		apiErr(w, "时间范围不合法：需为 HH:MM，且结束时间晚于开始时间（暂不支持跨零点）", 400)
		return
	}
	var next any
	var nextTs int64
	if enabled {
		nextTs = app.RelayScheduleNext(time.Now().Unix(), start, end, s.App.Loc())
		next = nextTs
	}
	if err := s.App.RelayStateUpsert(sid, accountKey, map[string]any{
		"checkin_enabled": enabled,
		"checkin_start":   start,
		"checkin_end":     end,
		"next_checkin_at": next,
	}); err != nil {
		apiErr(w, "保存失败", 500)
		return
	}
	// message 是前端 App.flash(r.message) 直接显示的文案，
	// 缺了它页面会闪一个空白提示（实测 admin-relay-accounts.js:38）
	msg := "已关闭自动签到"
	if enabled {
		msg = "已开启自动签到：每天在窗口内随机时间签到一次"
	}
	apiOK(w, map[string]any{
		"enabled":         enabled,
		"start":           start,
		"end":             end,
		"next_checkin_at": nextTs,
		"message":         msg,
	})
}

// adminRelayCheckinAll 立即给该渠道所有已保存账号各签一次到（并顺手刷新积分）
// 详细决策记录已移入知识库与提交说明。
func (s *Server) adminRelayCheckinAll(w http.ResponseWriter, r *http.Request, body map[string]any, ownerUID int) {
	sid := appInt(body, "source_id")
	if sid <= 0 {
		apiErr(w, "缺少 source_id", 400)
		return
	}
	// 归属校验（原来写死 user_id IS NULL 只认全局源，用户自有源永远匹配不到；
	// 开放给用户端后必须按 ownerUID 判定，否则用户 A 可对 B 的源发起签到）
	owner, ok := s.relaySourceFor(sid, ownerUID)
	if !ok {
		msg, code := relayErrNotFound()
		apiErr(w, msg, code)
		return
	}
	protocol := owner.Protocol
	if !app.RelayAccountSupported(protocol) {
		apiErr(w, "该渠道暂不支持签到", 404)
		return
	}

	accounts := s.App.RelayAccountKeysAll(sid, protocol)
	if len(accounts) == 0 {
		apiErr(w, "该渠道还没有已保存的账号", 400)
		return
	}

	now := time.Now().Unix()
	items := make([]map[string]any, 0, len(accounts))
	sum := map[string]int{"claimed": 0, "already": 0, "failed": 0, "unsupported": 0}
	seen := map[string]bool{}
	for _, acc := range accounts {
		key := acc.AccountKey
		// 同一账号可能配了多把密钥（主/备）：只签一次，避免重复请求与重复耗额度
		if key == "" || seen[key] {
			continue
		}
		seen[key] = true

		item := s.relayCheckinOne(sid, protocol, acc, now)
		items = append(items, item)
		if st, ok := item["state"].(string); ok {
			if _, known := sum[st]; known {
				sum[st]++
			}
		}
	}

	apiOK(w, map[string]any{
		"source_id": sid,
		"protocol":  protocol,
		"items":     relayCheckinItemsForOwner(items, ownerUID),
		"summary":   sum,
	})
}

// relayCheckinItemsForOwner 用户端（ownerUID>0）收掉每条结果里的上游原文；
// 管理员端保留完整 message / credits.error 供排查。
func relayCheckinItemsForOwner(items []map[string]any, ownerUID int) []map[string]any {
	if ownerUID == 0 {
		return items
	}
	for _, it := range items {
		if st, _ := it["state"].(string); st == "failed" {
			it["message"] = "签到失败，请检查凭据或稍后重试"
		}
		if cd, ok := it["credits"].(map[string]any); ok {
			if e, _ := cd["error"].(string); e != "" {
				cd["error"] = "积分查询失败"
			}
		}
	}
	return items
}

// ---- 合并自 admin-relay-checkin_part2.go ----

// 本文件由 admin-relay-checkin.go 按职责拆分而来（原文件超 200 行硬上限）。

// relayCheckinOne 对单个账号执行一次签到 + 积分刷新，返回该账号的结果项
// 详细决策记录已移入知识库与提交说明。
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
	alreadyDone := false
	// 今天已了结（可能是本进程或备用站签的）：如实回报，不再打上游。
	// 但只有「真的签到成功/已签」才算「今天已经签到过了」；失败与无活动要原样回报。
	if st.LastCheckinDate == time.Unix(now, 0).In(s.App.Loc()).Format("2006-01-02") &&
		app.RelayCheckinSettled(st.LastCheckinState) {
		alreadyDone = true
		msg := st.LastCheckinMsg
		if app.RelayCheckinSucceeded(st.LastCheckinState) {
			msg = "今天已经签到过了（" + st.LastCheckinMsg + "）"
		}
		r = app.RelayCheckinResult{State: st.LastCheckinState, Message: msg}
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
	// 已了结时不再回写：回写的包装文案下次会被再包一层，越套越长。
	if !alreadyDone {
		if err := s.App.RelayStateSaveCheckin(sid, key, r.State, r.Message, &next); err != nil {
			log.Printf("relay_checkin_all: 保存签到状态失败 source=%d key=%s: %v", sid, key, err)
		}
	}

	// 回读连败次数：SaveCheckin 里已经 +1 或清零，直接读库拿到**落库后**的真值，
	// 不在这里重算——重算就得复制一份「什么算 settled」的判断，容易与存储层漂移。
	failures := 0
	if st2 := s.App.RelayStateGet(sid, key); st2.AccountKey != "" {
		failures = st2.CheckinFailures
	}

	// 只有「真的签到成功」才回写签到时刻；失败、以及「该账号没有签到活动」
// 详细决策记录已移入知识库与提交说明。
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
// 详细决策记录已移入知识库与提交说明。
		"last_at":   lastAt,
		"last_date": lastDate,
		"credits":   creditDoc,
		// failures 连续失败次数：前端靠它显示「已连续失败 N 次」，
		// 让管理员一眼看出系统确实在重试（而不是只看到一条陈旧的失败文案）。
		"failures": failures,
	}
}

// ---- 合并自 admin-relay-checkin_part3.go ----

// 本文件由 admin-relay-checkin.go 按职责拆分而来（原文件超 200 行硬上限）。

// adminRelayCheckinSettings 自动签到配置读写（关/固定时间/当日窗口随机）
func (s *Server) adminRelayCheckinSettings(w http.ResponseWriter, r *http.Request, body map[string]any) {
	// 自动签到的读/写：关 / 固定时间 / 当日窗口内随机
// 详细决策记录已移入知识库与提交说明。
	sid := appInt(body, "source_id")
	if sid <= 0 {
		apiErr(w, "缺少 source_id", 400)
		return
	}
	if _, ok := body["enabled"]; !ok {
		// 读：渠道级签到配置。
// 详细决策记录已移入知识库与提交说明。
		rows, qerr := s.App.DB.Query(
			"SELECT checkin_enabled, checkin_start, checkin_end FROM relay_account_state WHERE source_id = ? ORDER BY id ASC", sid)
		isOn := false
		var start, end string
		type winKey struct{ s, e string }
		counts := map[winKey]int{}
		order := make([]winKey, 0, 4)
		sameFixed := true
		first := true
		if qerr == nil {
			for _, row := range rows {
				if intOfAny(row, "checkin_enabled") != 1 {
					continue
				}
				isOn = true
				s := strOf(row, "checkin_start")
				e := strOf(row, "checkin_end")
				k := winKey{s, e}
				if _, seen := counts[k]; !seen {
					order = append(order, k)
				}
				counts[k]++
				// fixed 判据：所有开启账号都是 start==end 且窗口相同
				if first {
					sameFixed = s != "" && s == e
					first = false
				} else if s != e || s != start {
					sameFixed = false
				}
				if start == "" {
					start, end = s, e
				}
			}
		}
		// 取出现次数最多的窗口（并列保持首次出现顺序，结果稳定可预期）
		best := 0
		for _, k := range order {
			if counts[k] > best {
				best = counts[k]
				start, end = k.s, k.e
			}
		}
		mode := "random"
		if isOn && sameFixed {
			mode = "fixed"
		}
		var startVal, endVal any
		if start != "" {
			startVal = start
		}
		if end != "" {
			endVal = end
		}
		apiOK(w, map[string]any{
			"enabled": isOn,
			"mode":    mode,
			"start":   startVal,
			"end":     endVal,
		})
		return
	}

	on := appInt(body, "enabled") == 1
	mode := strings.TrimSpace(strOf(body, "mode"))
	if mode != "fixed" {
		mode = "random"
	}
	start := strings.TrimSpace(strOf(body, "start"))
	end := strings.TrimSpace(strOf(body, "end"))
	if mode == "fixed" {
		if app.RelayScheduleTimeNorm(start) == "" {
			start = "09:00"
		}
		end = start
	} else {
		start, end = "00:00", "23:59"
	}
	// 时间窗必须同日且 end > start（跨零点明确拒绝，见 relayschedule.go）
	if on && app.RelayScheduleWindow(start, end) == nil {
		apiErr(w, "时间窗非法：结束时间必须晚于开始时间（不支持跨零点）", 400)
		return
	}

	enabledVal := 0
	if on {
		enabledVal = 1
	}
	// 下次签到时间：开启时按新的时间窗重排一次，关闭时清空
	var next any
	if on {
		next = app.RelayScheduleNext(time.Now().Unix(), start, end, s.App.Loc())
	}
	fields := map[string]any{
		"checkin_enabled": enabledVal,
		"checkin_start":   start,
		"checkin_end":     end,
		"next_checkin_at": next,
	}
	// 该源下所有账号一起改（含停用账号）：签到策略是渠道级设置，停用账号同样照常签到
	keys := s.App.SourceKeysAll(sid)
	src, qerr := s.App.DB.QueryRow("SELECT protocol FROM api_sources WHERE id = ?", sid)
	protocol := ""
	if qerr == nil && src != nil {
		protocol = strOf(src, "protocol")
	}
	n := 0
	for _, k := range keys {
		plain := s.App.KeyDecrypt(strOf(k, "key_value"))
		if plain == "" {
			continue
		}
		acctKey := app.RelayAccountKey(protocol, plain)
		if acctKey == "" {
			continue
		}
		f := map[string]any{"protocol": protocol}
		for kk, vv := range fields {
			f[kk] = vv
		}
		if err := s.App.RelayStateUpsert(sid, acctKey, f); err != nil {
			log.Printf("relay_checkin_settings: 保存失败 source=%d key=%s: %v", sid, acctKey, err)
			continue
		}
		n++
	}
	apiOK(w, map[string]any{
		"enabled": on,
		"mode":    mode,
		"start":   start,
		"end":     end,
		"updated": n,
	})
}
