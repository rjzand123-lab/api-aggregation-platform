// 反代账号被判「额度耗尽」前先实时查一次积分：还有余额就不锁账号（2026-12-19）。
package app

import "log"

// relayCreditsQuery 积分查询入口，测试可替换（默认走各渠道真实查询）
var relayCreditsQuery = func(a *App, protocol, plain string, keyID int) RelayCreditsResult {
	return a.RelayAccountCredits(protocol, plain, keyID)
}

// RelayCreditsStillAvailable 被判额度耗尽时，实时查询该反代账号是否仍有积分。
//
// 返回 true 仅当：渠道支持查积分、查询成功、余额 > 0。
// 查询失败 / 渠道不支持 → false，调用方维持原有的锁账号行为。
func (a *App) RelayCreditsStillAvailable(src, sk map[string]any) bool {
	if a == nil || src == nil || sk == nil {
		return false
	}
	protocol := strOf(src, "protocol")
	if !RelayAccountSupported(protocol) {
		return false
	}
	plain := a.KeyDecrypt(strOf(sk, "key_value"))
	if plain == "" {
		return false
	}
	keyID := intOf(sk, "id")
	r := relayCreditsQuery(a, protocol, plain, keyID)
	if !r.OK {
		log.Printf("积分复核: key=%d 查询失败（%s），维持额度耗尽判定", keyID, r.Error)
		return false
	}
	a.saveRelayCreditsSnapshot(src, sk, protocol, plain, r)
	if r.Remain > 0 {
		log.Printf("积分复核: key=%d 实时余额 %s > 0，不锁额度耗尽", keyID, trimNumStr(r.Remain))
		return true
	}
	return false
}

// saveRelayCreditsSnapshot 把实时积分写回账号状态，后台徽标与后续跳过判定都用这份
func (a *App) saveRelayCreditsSnapshot(src, sk map[string]any, protocol, plain string, r RelayCreditsResult) {
	if a.DB == nil {
		return
	}
	sid := intOf(src, "id")
	accKey := RelayAccountKey(protocol, plain)
	if sid <= 0 || accKey == "" {
		return
	}
	if err := a.RelayStateSaveCredits(sid, accKey, relayCreditsSnapshot(r), ""); err != nil {
		log.Printf("积分复核: key=%d 保存积分失败: %v", intOf(sk, "id"), err)
	}
}

// RelayCreditsClearQuotaLock 积分刷新确认余额 > 0 后，主动解除残留的额度耗尽冷却（2026-12-19）。
// 后台徽标读的就是这把锁，清掉后徽标随之恢复「可用」。
func (a *App) RelayCreditsClearQuotaLock(keyID int, remain float64) {
	if a == nil || keyID <= 0 || remain <= 0 || !a.QuotaCooldownActive(keyID) {
		return
	}
	a.QuotaCooldownClear(keyID)
	a.QuotaCooldownClearStamp(keyID)
	log.Printf("积分刷新: key=%d 余额 %s > 0，主动解除额度耗尽冷却", keyID, trimNumStr(remain))
}
