// 本文件由 grantbatch.go 按职责拆分而来（原文件超 200 行硬上限）。
package app

// expireGrantBatchesInto 结算过期批次并把 granted_balance 收敛到未过期之和
//
// 收敛方向只有「下调」：批次之和小于 granted_balance 时差额是历史无批次
// 入账（见 GrantBatchMigrateLegacy 的迁移口径），不能凭空抹掉。
func (a *App) expireGrantBatchesInto(userID int) {
	if userID <= 0 {
		return
	}
	expired := a.GrantBatchesExpire(userID)
	if expired <= 0 {
		return
	}
	// 已过期部分从总额里扣掉（走同一条 UPDATE，clamp ≥0 防负）
	a.DB.Exec("UPDATE users SET granted_balance = GREATEST(0, granted_balance - ?) WHERE id = ?",
		expired, userID)
	a.syncGrantedExpireAt(userID)
}

// grantBatchSourceOf 流水类型 → 批次来源标记
func grantBatchSourceOf(typ string) string {
	switch typ {
	case "redeem":
		return GrantBatchSourceRedeem
	case "checkin":
		return GrantBatchSourceCheckin
	}
	return GrantBatchSourceGrant
}
