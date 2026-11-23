// 反代账号签到与积分管理（对应 PHP api/admin-routes/relay-account.php 的三个 route
// + common/relay-state.php 的状态读写）。
//
// 三个 route：
//
//	relay_checkin_save     保存某账号的签到计划（启用/时间窗/下次时间）
//	relay_checkin_all      立即给该渠道所有已保存账号各签一次到
//	relay_credits_refresh  刷新账号积分
//
// 「哪些协议有账号视图」与「账号标识怎么算」都只认 app 包的单一来源
// （app.RelayAccountSupported / app.RelayAccountKey）。
package httpsrv

import (
	"encoding/json"
	"log"
	"net/http"
	"strings"
	"time"

	"aiapigo/internal/app"
)

// findRelayAccount 在源下按 accountKey 找账号
//
// 账号标识与「哪些协议有账号视图」都直接复用 app 包的单一来源
// （app.RelayAccountKey / app.RelayAccountSupported），本层不再各存一份，
// 否则新增协议时两处清单必然漂移（qoder 就是这么被漏掉的）。
func (s *Server) findRelayAccount(sourceID int, accountKey string) map[string]any {
	src, err := s.App.DB.QueryRow("SELECT protocol FROM api_sources WHERE id = ?", sourceID)
	if err != nil || src == nil {
		return nil
	}
	protocol := strOf(src, "protocol")
	if !app.RelayAccountSupported(protocol) {
		return nil
	}
	for _, k := range s.App.SourceKeysEnabled(sourceID) {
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

// adminRelayAccount 反代账号管理
func (s *Server) adminRelayAccount(w http.ResponseWriter, r *http.Request, route string, sess *session) {
	body, err := decodeJSONBody(r)
	if err != nil {
		apiErr(w, "请求体必须是合法的 JSON", 400)
		return
	}

	switch route {
	case "relay_checkin_save":
		sid := appInt(body, "source_id")
		accountKey := strings.TrimSpace(strOf(body, "account_key"))
		if sid <= 0 || accountKey == "" {
			apiErr(w, "缺少 source_id 或 account_key", 400)
			return
		}
		if s.findRelayAccount(sid, accountKey) == nil {
			apiErr(w, "账号不存在或该渠道不支持签到", 400)
			return
		}
		enabled := boolToIntVal(body["enabled"]) == 1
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

	case "relay_checkin_all":
		// 语义必须与 PHP api/admin-routes/relay-account.php 的 relay_checkin_all 一致：
		// **立即给该渠道所有已保存账号各签一次到**（并顺手刷新积分），不是「批量改调度计划」。
		//
		// 早期实现把它做成了「对所有账号应用同一签到时间段」，语义完全不同：
		//   - 真正想签到的人点这个按钮，实际什么都没签（只改了配置）
		//   - 还会拿 source_keys.note（人类可读名，如「GitHub」「269」）当 account_key，
		//     而真实 account_key 是凭据派生标识（如 trae 的 1945470076989146），
		//     于是往 relay_account_state 里写入一批永远对不上真实账号的垃圾行
		sid := appInt(body, "source_id")
		if sid <= 0 {
			apiErr(w, "缺少 source_id", 400)
			return
		}
		row, err := s.App.DB.QueryRow(
			"SELECT protocol FROM api_sources WHERE id = ? AND user_id IS NULL", sid)
		if err != nil || row == nil {
			apiErr(w, "该渠道暂不支持签到", 404)
			return
		}
		protocol := strOf(row, "protocol")
		if !app.RelayAccountSupported(protocol) {
			apiErr(w, "该渠道暂不支持签到", 404)
			return
		}

		accounts := s.App.RelayAccountKeys(sid, protocol)
		if len(accounts) == 0 {
			apiErr(w, "该渠道还没有已保存的启用账号", 400)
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

			items = append(items, map[string]any{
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
			})
			if _, ok := sum[r.State]; ok {
				sum[r.State]++
			}
		}

		apiOK(w, map[string]any{
			"source_id": sid,
			"protocol":  protocol,
			"items":     items,
			"summary":   sum,
		})

	case "relay_checkin_settings":
		// 自动签到的读/写：关 / 固定时间 / 当日窗口内随机
		//
		// 签名（写）：
		//   source_id  必填
		//   enabled    0 关闭 / 1 开启
		//   mode       fixed | random（enabled=1 时有意义）
		//   start/end  fixed 时两者相同；random 时通常 00:00–23:59
		//
		// 读（不带 enabled）返回该源当前配置，供弹窗回填下拉。
		sid := appInt(body, "source_id")
		if sid <= 0 {
			apiErr(w, "缺少 source_id", 400)
			return
		}
		if _, ok := body["enabled"]; !ok {
			// 读：取该源第一个账号的状态行作为代表（同一源的签到设置是同源的）
			var enabled, start, end any
			row, qerr := s.App.DB.QueryRow(
				"SELECT checkin_enabled, checkin_start, checkin_end FROM relay_account_state WHERE source_id = ? ORDER BY id ASC LIMIT 1", sid)
			if qerr == nil && row != nil {
				enabled = intOfAny(row, "checkin_enabled")
				start = strOf(row, "checkin_start")
				end = strOf(row, "checkin_end")
			}
			mode := "random"
			if s, _ := start.(string); s != "" && end != nil {
				if e, _ := end.(string); s != "" && s == e {
					mode = "fixed"
				}
			}
			isOn := false
			if n, ok := enabled.(int); ok && n == 1 {
				isOn = true
			}
			apiOK(w, map[string]any{
				"enabled": isOn,
				"mode":    mode,
				"start":   start,
				"end":     end,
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
		// 该源下所有账号一起改：签到策略是渠道级设置，不是单账号设置
		keys := s.App.SourceKeysEnabled(sid)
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

	case "relay_credits_settings":
		// 积分自动刷新间隔的读写（GET 语义用 POST 也一样，避免多一条路由）
		//
		// options：GitHub 上常见的档位（5/10/20/30/60 分钟）+ 自定义秒数。
		// 后端统一存秒，前端只管展示。
		if len(body) == 0 || strOf(body, "interval") == "" {
			apiOK(w, map[string]any{
				"interval": s.App.RelayCreditsTTLSeconds(),
				"options":  []int{300, 600, 1200, 1800, 3600},
			})
			return
		}
		sec := appInt(body, "interval")
		if sec < 60 || sec > 86400 {
			apiErr(w, "刷新间隔需在 1 分钟到 24 小时之间", 400)
			return
		}
		if err := s.App.SettingPut(app.RelayCreditsIntervalKey, itoa(sec)); err != nil {
			apiErr(w, "保存失败："+err.Error(), 500)
			return
		}
		apiOK(w, map[string]any{"interval": s.App.RelayCreditsTTLSeconds()})

	case "relay_device_get":
		// 读取某账号当前的设备身份（只读，供「设备身份」二级弹窗回显）
		//
		// 返回「实际生效的值」而不是「覆盖档里存了什么」：
		// 没有覆盖时返回按本机盐派生的默认值，并标记 overridden=false——
		// 否则界面上会显示空白，管理员无法判断到底在用哪组设备号。
		sid := appInt(body, "source_id")
		accountKey := strings.TrimSpace(strOf(body, "account_key"))
		if sid <= 0 || accountKey == "" {
			apiErr(w, "缺少 source_id 或 account_key", 400)
			return
		}
		machine, session, overridden, errMsg := s.App.RelayDeviceIdentity(sid, accountKey)
		if errMsg != "" {
			apiErr(w, errMsg, 400)
			return
		}
		apiOK(w, map[string]any{
			"machine_id": machine,
			"session_id": session,
			"overridden": overridden,
		})

	case "relay_device_reset":
		// 给某账号换一组设备号（X-Machine-ID / X-Session-ID）
		//
		// 为什么需要：上游把设备号当风控维度。账号被标记时换一组干净的设备号
		// 往往就能恢复，而默认设备号由本机盐派生、改盐会影响全站所有账号。
		// 这里按账号覆盖，只影响被点的那一个。
		//
		// which 参数（2026-11-23 新增）：
		//   machine 只随机 Machine-ID（Session-ID 保持原值）
		//   session 只随机 Session-ID（Machine-ID 保持原值）
		//   both / 缺省 两个都换
		//
		// 支持单独随机的原因：有时只需要换会话（上游按会话计数），
		// 而换机器号会被判定为「换了台设备」触发更严的风控。
		sid := appInt(body, "source_id")
		accountKey := strings.TrimSpace(strOf(body, "account_key"))
		if sid <= 0 || accountKey == "" {
			apiErr(w, "缺少 source_id 或 account_key", 400)
			return
		}
		src, qerr := s.App.DB.QueryRow("SELECT * FROM api_sources WHERE id = ?", sid)
		if qerr != nil || src == nil {
			apiErr(w, "源不存在", 400)
			return
		}
		which := strings.ToLower(strings.TrimSpace(strOf(body, "which")))
		if which != "machine" && which != "session" {
			which = "both"
		}
		// 需要保留另一个时，先取当前生效值（含默认派生值），避免只换一半变成「半对」——
		// 上游对「机器号与会话号不成对」是明确拒绝的。
		curMachine, curSession, _, _ := s.App.RelayDeviceIdentity(sid, accountKey)
		newMachine, newSession := app.NewRelayDevicePair()
		machine, session := newMachine, newSession
		switch which {
		case "machine":
			session = curSession
		case "session":
			machine = curMachine
		}
		fields := map[string]any{
			"protocol":       strOf(src, "protocol"),
			"device_machine": machine,
			"device_session": session,
			"device_seed":    "manual-" + machine[:8],
		}
		if err := s.App.RelayStateUpsert(sid, accountKey, fields); err != nil {
			apiErr(w, "保存设备号失败："+err.Error(), 500)
			return
		}
		// 清缓存，让新设备号立刻生效（不必等 TTL）
		app.RelayDeviceOverrideClear(accountKey)
		apiOK(w, map[string]any{
			"machine_id": machine,
			"session_id": session,
			"which":      which,
		})

	case "relay_device_clear":
		// 恢复默认：删掉覆盖档，回到"按本机盐派生"
		sid := appInt(body, "source_id")
		accountKey := strings.TrimSpace(strOf(body, "account_key"))
		if sid <= 0 || accountKey == "" {
			apiErr(w, "缺少 source_id 或 account_key", 400)
			return
		}
		fields := map[string]any{
			"device_machine": "",
			"device_session": "",
			"device_seed":    "",
		}
		if err := s.App.RelayStateUpsert(sid, accountKey, fields); err != nil {
			apiErr(w, "恢复默认设备号失败："+err.Error(), 500)
			return
		}
		app.RelayDeviceOverrideClear(accountKey)
		apiOK(w, map[string]any{"ok": true})

	case "relay_credits_refresh":
		sid := appInt(body, "source_id")
		accountKey := strings.TrimSpace(strOf(body, "account_key"))
		if sid <= 0 {
			apiErr(w, "缺少 source_id", 400)
			return
		}
		// 取该源的协议类型，决定用哪个探活实现
		src, qerr := s.App.DB.QueryRow("SELECT * FROM api_sources WHERE id = ?", sid)
		if qerr != nil || src == nil {
			apiErr(w, "源不存在", 400)
			return
		}
		protocol := strOf(src, "protocol")
		if !app.RelayAccountSupported(protocol) {
			apiErr(w, "该渠道暂不支持积分查询（"+protocol+"）", 400)
			return
		}
		// 定位要刷新的那个账号：带 account_key 时按它挑密钥，否则退回第一把。
		//
		// 早期实现「永远取第一个启用密钥」，多账号渠道点第二个账号的「刷新积分」
		// 实际刷的是第一个账号，还把结果写到第二个账号的状态行上（数字张冠李戴）。
		// PHP 侧 relay_account_find 是严格按 account_key 匹配的，这里对齐。
		keys := s.App.SourceKeysEnabled(sid)
		if len(keys) == 0 {
			apiErr(w, "该源没有启用的密钥", 400)
			return
		}
		want := strings.TrimSpace(strOf(body, "account_key"))
		var plain string
		var keyID int
		for _, k := range keys {
			p := s.App.KeyDecrypt(strOf(k, "key_value"))
			if p == "" {
				continue
			}
			if want == "" || app.RelayAccountKey(protocol, p) == want {
				plain, keyID = p, intOfAny(k, "id")
				break
			}
		}
		if plain == "" {
			if want != "" {
				apiErr(w, "账号不存在或该渠道不支持积分查询", 404)
				return
			}
			apiErr(w, "凭据解密失败", 400)
			return
		}
		// 各渠道的额度口径差异全部收敛在 app.RelayAccountCredits（单一来源），
		// 这里不再按协议各写一份 switch —— 那样每新增一个渠道就要改两处，
		// 且 qoder 的「主额度 + 加油包」这类口径根本没法在 HTTP 层重复实现。
		res := s.App.RelayAccountCredits(protocol, plain, keyID)
		var errMsg string
		var remain, total, consumed, ratio any
		if !res.OK {
			errMsg = res.Error
		} else {
			remain = res.Remain
			if res.Total != nil {
				total = *res.Total
			}
			if res.Consumed != nil {
				consumed = *res.Consumed
			}
			if res.Ratio != nil {
				ratio = *res.Ratio
			}
		}
		// 写缓存（失败时只写错误，不覆盖上次成功值）
		fields := map[string]any{
			"credits_at":    time.Now().Unix(),
			"credits_error": truncate(errMsg, 255),
		}
		// 只写拿到的数值：nil 会被拼成 '<nil>'，MySQL 报 1366 整条更新失败
		if errMsg == "" {
			if remain != nil {
				fields["credits_remain"] = remain
			}
			if total != nil {
				fields["credits_total"] = total
			}
			if consumed != nil {
				fields["credits_consumed"] = consumed
			}
			if ratio != nil {
				fields["credits_ratio"] = ratio
			}
			// 套餐明细落库：弹窗关掉再打开时「查积分」仍要能看到套餐，
			// 而不是只剩一个合计数字（WorkBuddy 的套餐是分开记账的）
			if len(res.Packages) > 0 {
				if b, jerr := json.Marshal(res.Packages); jerr == nil {
					fields["credits_packages"] = string(b)
				}
			}
		}
		// account_key 必须是与签到一致的派生标识（RelayAccountKey），
		// 不能用 note（人类可读名如「Trae 主账号8935」）——
		// 那样会往状态表里插一条对不上真实账号的孤儿行，签到历史与积分各存一份。
		if accountKey == "" {
			accountKey = app.RelayAccountKey(protocol, plain)
		}
		if accountKey == "" {
			apiErr(w, "无法识别账号标识", 400)
			return
		}
		// 同时写内存里的 protocol（避免 NOT NULL 列缺失导致写入失败）
		if _, ok := fields["protocol"]; !ok {
			fields["protocol"] = protocol
		}
		if err := s.App.RelayStateUpsert(sid, accountKey, fields); err != nil {
			log.Printf("relay_credits_refresh: 保存积分失败 source=%d key=%s: %v", sid, accountKey, err)
		}
		if errMsg != "" {
			apiErr(w, "刷新积分失败："+errMsg, 400)
			return
		}
		apiOK(w, map[string]any{
			"remain":      remain,
			"total":       total,
			"consumed":    consumed,
			"ratio":       ratio,
			"packages":    res.Packages,
			"account_key": accountKey,
		})
	}
}

// truncate 截断字符串（按 rune 计数）
func truncate(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n])
}
