// 反代账号签到调度（对应 PHP common/relay-schedule.php）。
//
// 设计要点：
//   - 时间窗只支持同日（end > start），跨零点（23:00–01:00）明确拒绝。
//     签到场景没必要跨零点，明确拒绝比悄悄算错好。
//   - 下次执行时间在窗口内**随机**，避免同一批账号在同一秒集中签到被上游风控。
//   - 失败重试：**指数退避**（60s → 120s → … → 30min 封顶，另加 0～20% 抖动），
//     对齐官方 dsh-connect-trae。早期固定 30 分钟会错过上游几分钟内就放开的
//     名额，导致站内多个账号一天只签到少数几个，详见 relayCheckinRetryDelay。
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

// RelayScheduleWindow 时间窗口转秒偏移 [start, end]；非法或 end<start 返回 nil
//
// 允许 start == end（退化成一个「固定时刻」窗口）：后台的「开启 · 固定时间」
// 就是把开始与结束填成同一时刻。早期判 b <= a 直接返回 nil，导致该模式
// **永远保存不了**（前端发 start==end，后端立刻回 400「结束时间必须晚于开始时间」），
// 下拉回填也永远对不上（库里只可能是 00:00/23:59）。
// 固定时刻的实际抖动由 RelayScheduleNext 的 `hi = lo + 60` 兜住（±60 秒内随机），
// 既保留防风控的随机性，又不会让多个账号同一秒打上游。
func RelayScheduleWindow(start, end string) *[2]int {
	s := RelayScheduleTimeNorm(start)
	e := RelayScheduleTimeNorm(end)
	if s == "" || e == "" {
		return nil
	}
	a := AtoiSafe(s[:2])*3600 + AtoiSafe(s[3:])*60
	b := AtoiSafe(e[:2])*3600 + AtoiSafe(e[3:])*60
	if b < a {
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
//
// 固定时刻窗口（start==end）在 span==0 时退化为该时刻本身；
// 若该时刻已过则顺延到明天同一时刻（由上面的 hi<=now 分支处理）。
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

// RelayScheduleNextDay 为「已了结的签到」排下一次：**下一个自然日窗口内随机**
//
// 与 RelayScheduleNext(now+86400, ...) 的区别（这是签到时刻逐日漂移的根因）：
// 后者把「明天此刻」当作下界，RelayScheduleNext 里 `if now > lo { lo = now }`
// 于是明天只能在「今天签到的时刻 ~ 窗口末尾」之间抽——今天 09:00 签、明天只能
// 09:00 之后，明天 15:00 签、后天只能 15:00 之后，长期一路漂到窗口末尾。
// 这里显式用**明天窗口起点**作下界，每天都是完整窗口内随机，不累积偏移。
func RelayScheduleNextDay(from int64, start, end string, loc *time.Location) int64 {
	w := RelayScheduleWindow(start, end)
	win := [2]int{0, 86340}
	if w != nil {
		win = *w
	}
	// 明天零点 = 今天零点 + 86400（loc 固定时区，不受夏令时影响）
	t := time.Unix(from, 0).In(loc)
	dayStart := time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, loc).Unix()
	lo := dayStart + 86400 + int64(win[0])
	hi := dayStart + 86400 + int64(win[1])
	if hi <= lo {
		hi = lo + 60
	}
	return lo + rand.Int63n(hi-lo+1)
}

// 签到失败后的退避参数（对齐官方 dsh-connect-trae 的 auto-checkin.ts）
//
// 为什么必须是**指数**退避而不是固定 30 分钟：
//
// 上游 9074「当前参与用户太多」是抢名额没抢到，名额是别人陆续释放的，
// 往往几分钟内就能再抢。固定 30 分钟等于「第一分钟没抢到就等到半小时后」，
// 而那时名额早被别人抢完——站内 5 个账号一天下来只有 3 个签到的直接原因
// 就在这里。
//
// 插件原式（lib/index.js 的 foldCheckin）：
//
//	step = min(1800, 30000 * 2 ** min(failures, 6))   // 毫秒
//
// 即 60s → 120s → 240s → 480s → 960s → 1800s 封顶。
// 注意它从 **60 秒**起步（failures=1 时 30*2^1），不是 30 秒。
const (
	// relayCheckinRetryBase 退避基数（秒）
	//
	// 实际间隔是 base * 2^failures，所以首次失败（failures=1）得 60 秒。
	relayCheckinRetryBase = 30
	// relayCheckinRetryCap 退避上限（秒）
	//
	// 30 分钟：到这一步说明上游确实一直在拒，再密集试探只是浪费请求。
	relayCheckinRetryCap = 1800
	// relayCheckinRetryMaxShift 参与位移的最大失败次数
	//
	// 与插件 `min(failures, 6)` 完全一致：failures 超过 6 后
	// 30*2^6=1920 已超封顶，再算没有意义且会溢出。
	relayCheckinRetryMaxShift = 6
	// relayCheckinRetrySpreadPct 退避上额外叠加的抖动百分比（0～该值）
	//
	// 对齐插件 RETRY_SPREAD_RATIO=0.2。只加不减：缩短等待会让退避变成热循环。
	relayCheckinRetrySpreadPct = 20
)

// relayCheckinRetryDelay 连续失败 failures 次之后的重试间隔（秒）
//
// 纯函数，便于单测锁定「递增 + 封顶」两条性质。
// failures<=0 按首次失败处理；公式与插件逐项对齐：base * 2^min(failures,6)。
func relayCheckinRetryDelay(failures int) int {
	if failures < 1 {
		failures = 1
	}
	if failures > relayCheckinRetryMaxShift {
		failures = relayCheckinRetryMaxShift
	}
	delay := relayCheckinRetryBase
	for i := 0; i < failures; i++ {
		delay *= 2
	}
	if delay > relayCheckinRetryCap {
		delay = relayCheckinRetryCap
	}
	return delay
}

// RelayScheduleRetry 签到失败后的重试时间戳（指数退避）
//
// failures 是该账号的**连续**失败次数（relay_account_state.checkin_failures）：
// 首次失败 60 秒后再试，之后 120s / 240s / 480s / 960s，最多 30 分钟。
//
// 叠加 0～20% 的**正向**抖动（对齐插件 RETRY_SPREAD_RATIO）：
// 站内多个账号同时失败时，没有抖动会让它们在同一秒一起重试，
// 把上游的拥挤原样复现一遍。只加不减——抖动缩短等待会把退避变成热循环。
//
// 若退避时刻已越过今天窗口末尾，则排到明天窗口起点之后——
// 继续在今天窗口外重试只会空转。
func RelayScheduleRetry(now int64, start, end string, loc *time.Location, failures int) int64 {
	delay := relayCheckinRetryDelay(failures)
	// 0～20% 正向抖动
	if j := delay * relayCheckinRetrySpreadPct / 100; j > 0 {
		delay += rand.Intn(j + 1)
	}
	retry := now + int64(delay)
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
