// 反代账号「纳入签到」的主动初始化：保存渠道后立即为全部账号建状态行。
package app

import (
	"log"
)

// RelayInitAccountStates 为某源的所有密钥（含停用）建反代状态行（幂等）。
// 只在「保存反代渠道」后调用；返回新建的账号数（已有状态行不算）。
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

	// 含停用账号：停用只停转发，签到照常，状态行同样要建。
	for _, acc := range a.RelayAccountKeysAll(sourceID, protocol) {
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
