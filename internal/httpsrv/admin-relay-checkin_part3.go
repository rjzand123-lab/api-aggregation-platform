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
		// 读：渠道级签到配置。
		//
		// 曾经只取「该源第一个账号」作代表，但单账号行允许逐账号设不同窗口，
		// 多账号渠道就会显示一个与部分账号不符的值（改了 A 号、B 号还是旧的，
		// 下拉却只反映 A）。这里按真实分布回填：
		//   enabled —— 任一账号开启即为 true（只要还有人自动签到就不该显示「关闭」）
		//   start/end —— 取「已开启账号」里出现最多的窗口（并列取最早出现的）
		//   mode —— 所有开启账号窗口一致且 start==end 才是 fixed，否则 random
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
