// 本文件由 admin-relay-checkin.go 按职责拆分而来（原文件超 200 行硬上限）。
package httpsrv

import (
	"aiapigo/internal/app"
	"log"
	"net/http"
	"strings"
	"time"
)

// adminRelayCheckinSettings 自动签到配置读写（关/固定时间/当日窗口随机）
func (s *Server) adminRelayCheckinSettings(w http.ResponseWriter, r *http.Request, body map[string]any) {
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
}
