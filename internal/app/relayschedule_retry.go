// 签到失败后的指数退避（对应 PHP relay-schedule.php 的 retry 段）。
//
// 从 relayschedule.go 拆出（原文件 217 行）。拆分依据：前半是「什么时候签」
// （时间窗解析 + 窗口内随机），本文件是「失败了多久再签」（退避曲线 + 抖动 +
// 越界顺延）——一个是正常调度，一个是异常重试，两者的调参依据完全不同。
package app

import (
	"math/rand"
	"time"
)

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
