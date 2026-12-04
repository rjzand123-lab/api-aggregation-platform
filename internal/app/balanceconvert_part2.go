// 本文件由 balanceconvert.go 按职责拆分而来（原文件超 200 行硬上限）。
//
// 职责：事务内按 FIFO 扣减未过期赠送批次。
// 与 internal/app/grantbatch_part2.go 的 GrantBatchesConsume 是同一口径的两份实现，
// 差别只在连接来源：那个走 a.DB（另开连接），事务内不能用，故此处收 tx。
package app

import (
	"aiapigo/internal/mydb"
	"time"
)

// convertConsumeBatches 事务内按 FIFO 扣减未过期批次，返回实际扣到的金额
//
// 与 GrantBatchesConsume 的区别：那个走 a.DB（另开连接），事务内不能用，
// 因此这里内联同一口径（先到期先扣、跳过已过期与零剩余）。
func (a *App) convertConsumeBatches(tx *mydb.Tx, userID int, want float64) float64 {
	rows, err := tx.Query(
		`SELECT id, remain, expire_at FROM user_grant_batches
		 WHERE user_id = ? AND remain > 0
		 ORDER BY (expire_at IS NULL) ASC, expire_at ASC, id ASC`, userID)
	if err != nil {
		return 0
	}
	now := a.Now()
	left := roundTo(want, 6)
	done := 0.0
	for _, r := range rows {
		if left <= 0 {
			break
		}
		remain := roundTo(floatOf(r, "remain"), 6)
		if remain <= 0 {
			continue
		}
		// 已过期批次不参与（由 expireGrantBatchesInto 清零）
		if exp := strOf(r, "expire_at"); exp != "" {
			if t, perr := time.ParseInLocation("2006-01-02 15:04:05", exp, a.locOrUTC()); perr == nil && !t.After(now) {
				continue
			}
		}
		take := remain
		if take > left {
			take = left
		}
		tx.Exec("UPDATE user_grant_batches SET remain = GREATEST(0, remain - ?) WHERE id = ?",
			take, intOf(r, "id"))
		left = roundTo(left-take, 6)
		done = roundTo(done+take, 6)
	}
	return done
}