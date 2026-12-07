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
	// FOR UPDATE：转换是「先读 remain 再扣」，同一个用户并发转换时两个事务会读到
	// 同一个 remain 各扣一次，把批次扣穿（欠账）。行锁让第二个事务排队、重读到新值。
	rows, err := tx.Query(
		`SELECT id, remain, expire_at FROM user_grant_batches
		 WHERE user_id = ? AND remain > 0
		 ORDER BY (expire_at IS NULL) ASC, expire_at ASC, id ASC FOR UPDATE`, userID)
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
		// 条件更新 + 影响行数判定：拿不到行说明这批已被别处扣掉/清零，
		// 本次不计入已扣金额（宁可少转，不可凭空多转）。
		affected, _, uerr := tx.Exec(
			"UPDATE user_grant_batches SET remain = remain - ? WHERE id = ? AND remain >= ?",
			take, intOf(r, "id"), take)
		if uerr != nil || affected != 1 {
			continue
		}
		left = roundTo(left-take, 6)
		done = roundTo(done+take, 6)
	}
	return done
}
