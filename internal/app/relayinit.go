// 反代账号「纳入签到」的主动初始化。
//
// 背景（2026-11-26 用户反馈）：新增账号后必须等定时调度（每分钟一轮）
// 首次发现它，才会建状态行并开启自动签到。在那一轮之前：
//
//	· 账号块里「自动签到」是未勾选状态（RelayStateDefaults 的 CheckinEnabled=0）
//	· 没有 next_checkin_at，签到永远不会排队
//	· 管理员只能手动点「一键签到」，否则这个账号一直不参与自动签到
//
// 而且 cron 首次发现时把 next_checkin_at 排到「今天剩余时间随机」——
// 21:10 新增可能排到 23:46，看起来就像「没纳入签到」。
//
// 本文件提供保存渠道后立即建状态行的入口，让新账号当场进入签到体系：
//
//	· 建行 + checkin_enabled=1（与 cron 首次发现口径一致）
//	· next_checkin_at 仍按「今天窗口内随机」排（不打破防风控的随机性）
//	· 已存在的账号绝不覆盖（管理员手动关掉的签到不能被一次保存重新打开）
package app

import (
	"log"
)

// RelayInitAccountStates 为某源的所有启用密钥建反代状态行（幂等）
//
// 只在「保存反代渠道」后调用。返回新建的账号数（已有状态行的不算）。
//
// 为什么不在 cron 里做同样的事就够了：cron 是**每分钟一轮**且要遍历
// 全部源，新增账号最快也要等到下一轮；而管理员保存完立刻打开明细，
// 看到的却是「未勾选自动签到」——中间的时序差就是这次反馈的根因。
func (a *App) RelayInitAccountStates(sourceID int, protocol string) int {
	if sourceID <= 0 || protocol == "" {
		return 0
	}
	if !RelayProtocols()[protocol] {
		return 0
	}
	// 账号维度去重：同一账号配了主/备多把密钥只建一行
	seen := map[string]bool{}
	created := 0
	now := a.Now()

	for _, acc := range a.RelayAccountKeys(sourceID, protocol) {
		if acc.AccountKey == "" || seen[acc.AccountKey] {
			continue
		}
		seen[acc.AccountKey] = true

		// 已有状态行：只补协议（老数据可能缺），绝不覆盖签到开关。
		// 这一条是安全底线——管理员手动关掉某个账号的自动签到，
		// 不能因为「又保存了一次渠道」就被重新打开。
		st := a.RelayStateGet(sourceID, acc.AccountKey)
		if st.Protocol != "" {
			if st.Protocol != protocol {
				_ = a.RelayStateUpsert(sourceID, acc.AccountKey, map[string]any{"protocol": protocol})
			}
			continue
		}

		// 新账号：与 cron 首次发现完全同一口径（全天窗口内随机）。
		next := RelayScheduleNext(now.Unix(), "00:00", "23:59", a.Loc())
		if err := a.RelayStateUpsert(sourceID, acc.AccountKey, map[string]any{
			"protocol":        protocol,
			"checkin_enabled": 1,
			"checkin_start":   "00:00",
			"checkin_end":     "23:59",
			"next_checkin_at": next,
		}); err != nil {
			log.Printf("relay: 初始化账号状态失败 src=%d key=%s: %v", sourceID, acc.AccountKey, err)
			continue
		}
		created++
	}
	return created
}
