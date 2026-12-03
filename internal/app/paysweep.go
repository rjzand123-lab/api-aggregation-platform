// 支付订单的定时查单兜底（paysweep.go，2026-12-03）。
//
// ## 为什么必须有
//
// 平台文档四处强调「不要依赖回调，务必保留定时查单兜底」。原先唯一的查单
// 触发是前端轮询（pay_status），用户一关页面就没有了：
//
//	用户下单 → 打开支付页 → 付完直接关掉浏览器 → 回调没配（pay_notify_base
//	为空时不传 notify_url）→ 这笔钱停在 CREATED → 30 分钟后被 productexpire
//	关成 CLOSED → 再查单落到 payDecisionManual 只留日志，钱收了没入账
//
// 定时查单补的就是这条断链：主动、不依赖时机、不依赖用户在不在。
//
// ## 为什么不复用 PayExpireOrders 的扫描
//
// 那一步扫的是「已过期」的（关单 + 归还库存），本步扫的是「还没过期、
// 还 CREATED」的（还有可能已付）。两者条件互斥、动作互斥，合并会变成
// 一个既关单又查单的函数，两个方向的幂等判据也会混在一起。
//
// ## 频率与成本
//
// 每笔单只在「下单后 3 分钟内」被查（更早用户还没扫完码，查了也是
// CREATED），单轮最多 paySweepBatch 笔，且同一条订单 30 秒内不重复查。
// 正常运营时一轮 0~2 次外部请求，不会把平台打到限流。
package app

import (
	"log"
	"time"
)

const (
	// paySweepBatch 单轮最多查几笔（调度器是单 goroutine，必须限住时长）
	paySweepBatch = 20
	// paySweepWindow 只查最近这段时间内建的未付单
	//
	// 为什么是 3 分钟：平台回调通常几秒到几十秒内到，超过 3 分钟还没确认的
	// 单基本是「用户没付」。继续查只会无限消耗外部请求，而真正到账的漏网单
	// 由 payDecisionManual 的人工核对路径兜底。
	paySweepWindow = 3 * time.Minute
	// paySweepRetryGap 同一笔单两次查单的最小间隔
	//
	// 调度器每分钟一轮，有了这个间隔就等价于「最多每 30 秒查一次」，
	// 避免未来把 tick 调密时对同一笔单连打。
	paySweepRetryGap = 30 * time.Second
)

// paySweepLast 上次查单时刻（进程内）。单实例部署足够；
// 多实例时会各查各的，但查单本身是幂等的只读操作，重复无害。
var paySweepLast time.Time

// PaySweepPending 对「还没过期且仍 CREATED」的订单主动查一次平台状态
//
// 走的是与回调、前端轮询完全相同的入账路径（SyncPayOrder → confirmAndSettle
// → paySettleDecision），因此「回调严格、定时宽松」这种后门不可能出现。
func (a *App) PaySweepPending() int {
	if a == nil || a.DB == nil {
		return 0
	}
	now := a.Now()
	if !paySweepLast.IsZero() && now.Sub(paySweepLast) < paySweepRetryGap {
		return 0
	}
	// 平台未配置时直接跳过：NewPayClient 会返回错误，但每轮为每笔单
	// 各读两次 settings 再失败是白花钱，入口判一次即可。
	if _, err := a.NewPayClient(); err != nil {
		return 0
	}
	paySweepLast = now

	rows, err := a.DB.Query(
		`SELECT out_trade_no FROM pay_orders
		 WHERE status = ? AND created_at >= ?
		 ORDER BY id ASC LIMIT ?`,
		PayStatusCreated, now.Add(-paySweepWindow).Format("2006-01-02 15:04:05"),
		paySweepBatch)
	if err != nil {
		return 0
	}
	synced := 0
	for _, row := range rows {
		no := strOf(row, "out_trade_no")
		if no == "" {
			continue
		}
		// 单笔失败只跳过：平台抖动不该让这一轮整体退出，
		// 下一轮（30 秒后）会重试同一笔。
		if _, err := a.SyncPayOrder(no); err == nil {
			synced++
		}
	}
	if synced > 0 {
		log.Printf("pay: 定时查单兜底完成 %d 笔", synced)
	}
	return synced
}
