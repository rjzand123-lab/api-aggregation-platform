// 本文件由 grantbatch.go 按职责拆分而来（原文件超 200 行硬上限）。
//
// 职责：批次的**读与扣减**（剩余量汇总、扣减、过期时间同步）。
// 「历史数据补批次」的一次性迁移拆在 grantbatch_migrate.go：它只在启动
// 迁移时跑一次，与每次扣费都要走的本文件失败面完全不同，混在一起会把
// 本文件推到 200 行目标线以上。
package app

import (
	"log"
	"time"

	"aiapigo/internal/mydb"
)

// GrantRemainSum 未过期批次的剩余总额
func (a *App) GrantRemainSum(userID int) float64 {
	sum := 0.0
	now := a.Now()
	for _, b := range a.GrantBatches(userID) {
		if b.Remain <= 0 {
			continue
		}
		if b.ExpireAt != nil && !b.ExpireAt.After(now) {
			continue
		}
		sum += b.Remain
	}
	return roundTo(sum, 6)
}

// GrantBatchesConsume 扣减赠送额度（FIFO：先到期的先扣），返回实际扣掉的金额
//
// ## 2026-12-07 重写（审查 #5）：行锁 + 条件更新
//
// 旧实现先从无锁的 SELECT 读一批 remain，再逐条
//
//	UPDATE user_grant_batches SET remain = GREATEST(0, remain - ?) WHERE id = ?
//
// 没有上限条件、不看影响行数。两个并发请求同时读到 remain=10、各扣 10，
// 账面记了 20 而库里只有 10；GREATEST 把差额静默吞掉，于是 remain 之和与
// users.granted_balance 长期漂移（到期结算按 remain 算金额，漂移又会被
// 放大成一次多扣）。
//
// 现在照 usergrant/store_consume.go 的 ConsumeTier 同一套做法：
//
//	① 事务内 SELECT ... FOR UPDATE 锁住该用户全部批次行，读到的是库里最新值
//	② 写入带 AND remain >= ? 上限条件并检查影响行数，作为行锁之外的第二道闸
//	③ 只把真正扣到的金额计入返回值
//
// ## 「扣穿」时返回什么
//
// 返回值仍是**实际扣到的金额**（可能小于 want）。差额由调用方
// （logging_part4.go 的 billingApply）按「无批次赠送」从余额总额里扣 ——
// 这是改造前就有的口径：历史无批次入账的赠送只能随总额扣。被禁止的是
// 「扣到的金额大于批次实际剩余」，那种情况现在不可能发生。
//
// 事务失败时返回 0 并打日志：此时批次一分未动，而调用方仍会按 granted_balance
// 扣总额，代价是 remain 之和偏高（下次到期会多算一点过期额）。宁可让它偏高
// 也不在这里回退成「直接扣余额」——那会变成用户没同意过的二次收费。
func (a *App) GrantBatchesConsume(userID int, want float64) float64 {
	if userID <= 0 || want <= 0 || a.DB == nil {
		return 0
	}
	now := a.Now()
	done := 0.0
	err := a.DB.Tx(func(tx *mydb.Tx) error {
		rows, err := tx.Query(
			"SELECT id, remain, expire_at FROM user_grant_batches WHERE user_id = ? "+
				"ORDER BY (expire_at IS NULL) ASC, expire_at ASC, id ASC FOR UPDATE", userID)
		if err != nil {
			return err
		}
		left := roundTo(want, 6)
		for _, r := range rows {
			if left <= 0 {
				break
			}
			remain := roundTo(floatOf(r, "remain"), 6)
			if remain <= 0 {
				continue
			}
			// 已过期批次不参与扣减（由 expireGrantBatchesInto 清零）
			if s := strOf(r, "expire_at"); s != "" {
				if t, perr := time.ParseInLocation("2006-01-02 15:04:05", s, a.locOrUTC()); perr == nil && !t.After(now) {
					continue
				}
			}
			take := remain
			if take > left {
				take = left
			}
			affected, _, err := tx.Exec(
				"UPDATE user_grant_batches SET remain = remain - ? WHERE id = ? AND remain >= ?",
				take, intOf(r, "id"), take)
			if err != nil {
				return err
			}
			if affected == 0 {
				// 行锁期间被别的事务改过（理论上不会发生）：跳过这批，
				// 剩余量留给后面的批次，绝不在这里重复记同一份量。
				continue
			}
			left = roundTo(left-take, 6)
			done = roundTo(done+take, 6)
		}
		return nil
	})
	if err != nil {
		log.Printf("[billing] 赠送批次扣减失败 user=%d want=%v: %v（本次未从批次扣，remain 之和会偏高）",
			userID, want, err)
		return 0
	}
	return done
}

// syncGrantedExpireAt 把 users.granted_expire_at 同步为「未过期批次里最晚的到期时间」
//
// 全部批次都永不过期（或没有批次）时写 NULL，表示赠送不会自动清零。
func (a *App) syncGrantedExpireAt(userID int) {
	if userID <= 0 {
		return
	}
	now := a.Now()
	var latest *time.Time
	hasForever := false
	for _, b := range a.GrantBatches(userID) {
		if b.Remain <= 0 {
			continue
		}
		if b.ExpireAt == nil {
			hasForever = true
			continue
		}
		if !b.ExpireAt.After(now) {
			continue
		}
		if latest == nil || b.ExpireAt.After(*latest) {
			t := *b.ExpireAt
			latest = &t
		}
	}
	if hasForever || latest == nil {
		a.DB.Exec("UPDATE users SET granted_expire_at = NULL WHERE id = ?", userID)
		return
	}
	a.DB.Exec("UPDATE users SET granted_expire_at = ? WHERE id = ?",
		latest.Format("2006-01-02 15:04:05"), userID)
}
