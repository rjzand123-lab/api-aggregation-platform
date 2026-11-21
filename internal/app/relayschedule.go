// 反代账号签到调度（对应 PHP common/relay-schedule.php）。
//
// 设计要点：
//   - 时间窗只支持同日（end > start），跨零点（23:00–01:00）明确拒绝。
//     签到场景没必要跨零点，明确拒绝比悄悄算错好。
//   - 下次执行时间在窗口内**随机**，避免同一批账号在同一秒集中签到被上游风控。
//   - 失败重试：30 分钟后若仍在今天窗口内则今天重试，否则排到明天，
//     防止失败后每 30 分钟无限重试。
package app

import (
	"math/rand"
	"strings"
	"time"
)

// RelayScheduleTimeValid 校验 HH:MM 格式
func RelayScheduleTimeValid(v string) bool {
	if len(v) != 5 || v[2] != ':' {
		return false
	}
	hh := AtoiSafe(v[:2])
	mm := AtoiSafe(v[3:])
	if hh < 0 || hh > 23 || mm < 0 || mm > 59 {
		return false
	}
	// 拒绝 "1:30" 这类未补零写法（与 PHP 正则一致）
	for i := 0; i < 5; i++ {
		if i == 2 {
			continue
		}
		if v[i] < '0' || v[i] > '9' {
			return false
		}
	}
	return true
}

// RelayScheduleTimeNorm 归一为 HH:MM；非法返回空串
func RelayScheduleTimeNorm(v string) string {
	v = strings.TrimSpace(v)
	if RelayScheduleTimeValid(v) {
		return v
	}
	return ""
}

// RelayScheduleWindow 时间窗口转秒偏移 [start, end]；非法或 end<=start 返回 nil
func RelayScheduleWindow(start, end string) *[2]int {
	s := RelayScheduleTimeNorm(start)
	e := RelayScheduleTimeNorm(end)
	if s == "" || e == "" {
		return nil
	}
	a := AtoiSafe(s[:2])*3600 + AtoiSafe(s[3:])*60
	b := AtoiSafe(e[:2])*3600 + AtoiSafe(e[3:])*60
	if b <= a {
		return nil
	}
	return &[2]int{a, b}
}

// relayScheduleTodayRange 今天窗口的 [起, 止] 时间戳
func relayScheduleTodayRange(now int64, w [2]int, loc *time.Location) (int64, int64) {
	t := time.Unix(now, 0).In(loc)
	dayStart := time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, loc).Unix()
	return dayStart + int64(w[0]), dayStart + int64(w[1])
}

// RelayScheduleNext 下一次签到时间戳：今天窗口内随机（不早于 from）；今天已过则顺延到明天
func RelayScheduleNext(from int64, start, end string, loc *time.Location) int64 {
	w := RelayScheduleWindow(start, end)
	win := [2]int{0, 86340}
	if w != nil {
		win = *w
	}
	lo, hi := relayScheduleTodayRange(from, win, loc)
	now := from
	if hi <= now {
		lo += 86400
		hi += 86400
		now = lo
	}
	if now > lo {
		lo = now
	}
	if hi <= lo {
		hi = lo + 60
	}
	// 窗口内随机，避免同批账号同秒签到触发上游风控
	span := hi - lo
	if span <= 0 {
		return lo
	}
	return lo + rand.Int63n(span+1)
}

// RelayScheduleRetry 签到失败后的重试时间戳
//
// 30 分钟后仍落在今天窗口内就今天重试，否则排到明天窗口。
func RelayScheduleRetry(now int64, start, end string, loc *time.Location) int64 {
	retry := now + 1800
	if w := RelayScheduleWindow(start, end); w != nil {
		_, hi := relayScheduleTodayRange(now, *w, loc)
		if retry < hi {
			return retry
		}
		// 明天窗口起点之后 30 分钟
		lo, _ := relayScheduleTodayRange(now, *w, loc)
		return lo + 86400 + 1800
	}
	return retry
}
