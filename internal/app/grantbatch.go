// 赠送额度分批记账（按金额加权过期）。
// 详细决策记录已移入知识库与提交说明。
package app

import (
	"aiapigo/internal/mydb"
	"log"
	"time"
)

// GrantBatch 一批赠送额度
type GrantBatch struct {
	ID       int64
	UserID   int
	Amount   float64
	Remain   float64
	Source   string
	Remark   string
	CreateAt time.Time
	ExpireAt *time.Time // nil = 永不过期
}

// GrantBatchSourceRedeem 卡密兑换
const (
	GrantBatchSourceRedeem  = "redeem"
	GrantBatchSourceGrant   = "grant"
	GrantBatchSourceCheckin = "checkin"
)

// SettingGrantExpireDays 赠送额度默认有效期（天，0 = 永久有效）
// 详细决策记录已移入知识库与提交说明。
const SettingGrantExpireDays = "grant_expire_days"

// resolveGrantExpireDays 解析一批赠送实际使用的有效期天数
//
// 返回值语义：>0 天 / 0 永久有效。
// 入参 -1 是「显式永久」的哨兵值：跳过全局默认，直接永久。
func (a *App) resolveGrantExpireDays(expireDays int) int {
	if expireDays < 0 {
		return 0 // 显式永久：调用方明确不要全局默认
	}
	if expireDays > 0 {
		return expireDays // 单笔优先
	}
	// 未指定：用全局默认（缺省 0 = 永久，与改造前一致）
	n := a.SettingInt(SettingGrantExpireDays, 0)
	if n < 0 {
		return 0
	}
	return n
}

// GrantBatchAdd 新增一批赠送额度
// 详细决策记录已移入知识库与提交说明。
func (a *App) GrantBatchAdd(userID int, amount float64, source, remark string, expireDays int) {
	if userID <= 0 || amount <= 0 {
		return
	}
	// 阶段 6 迁移后旧入口关闭（grantbatch_legacy_consume=0）：不再新增旧批次
	if !a.GrantBatchLegacyConsumeEnabled() {
		return
	}
	expireDays = a.resolveGrantExpireDays(expireDays)
	now := a.Now()
	var expire any
	if expireDays > 0 {
		expire = now.AddDate(0, 0, expireDays).Format("2006-01-02 15:04:05")
	}
	a.DB.Exec(
		`INSERT INTO user_grant_batches (user_id, amount, remain, source, remark, created_at, expire_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?)`,
		userID, roundTo(amount, 6), roundTo(amount, 6),
		TruncRunes(source, 32), TruncRunes(remark, 200),
		now.Format("2006-01-02 15:04:05"), expire)

	// 单一过期时间字段仍需维护：用户端「赠送余额到期时间」展示读的是它。
	// 口径取「所有未过期批次里最晚的那个」——展示语义是「还有赠送能用到什么时候」。
	a.syncGrantedExpireAt(userID)
}

// GrantBatches 取某用户的全部批次（按到期时间升序，NULL 排最后 = FIFO 顺序）
func (a *App) GrantBatches(userID int) []GrantBatch {
	if userID <= 0 {
		return nil
	}
	rows, err := a.DB.Query(
		`SELECT id, user_id, amount, remain, source, remark, created_at, expire_at
		 FROM user_grant_batches WHERE user_id = ?
		 ORDER BY (expire_at IS NULL) ASC, expire_at ASC, id ASC`, userID)
	if err != nil {
		return nil
	}
	out := make([]GrantBatch, 0, len(rows))
	for _, r := range rows {
		b := GrantBatch{
			ID:     int64(intOf(r, "id")),
			UserID: intOf(r, "user_id"),
			Amount: floatOf(r, "amount"),
			Remain: floatOf(r, "remain"),
			Source: strOf(r, "source"),
			Remark: strOf(r, "remark"),
		}
		if s := strOf(r, "created_at"); s != "" {
			if t, e := time.ParseInLocation("2006-01-02 15:04:05", s, a.locOrUTC()); e == nil {
				b.CreateAt = t
			}
		}
		if s := strOf(r, "expire_at"); s != "" {
			if t, e := time.ParseInLocation("2006-01-02 15:04:05", s, a.locOrUTC()); e == nil {
				b.ExpireAt = &t
			}
		}
		out = append(out, b)
	}
	return out
}

// 到期结算的唯一实现是 grantbatch_part3.go 的 expireGrantBatchesInto
// （事务 + 批次 CAS 清零 + 与余额同语句同减 + 流水/审计）。
// 这里曾有一份「只清 remain、不动余额」的旧实现，2026-12-07 审查确认它已无调用方，
// 且口径错误（会把未用完的赠送额转成永久余额），已删除。

// ---- 合并自 grantbatch_part2.go ----

// 本文件由 grantbatch.go 按职责拆分而来（原文件超 200 行硬上限）。
// 详细决策记录已移入知识库与提交说明。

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
// 详细决策记录已移入知识库与提交说明。
func (a *App) GrantBatchesConsume(userID int, want float64) float64 {
	if userID <= 0 || want <= 0 || a.DB == nil {
		return 0
	}
	// 阶段 6 迁移后旧入口关闭（grantbatch_legacy_consume=0）：不再扣旧批次
	if !a.GrantBatchLegacyConsumeEnabled() {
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

// ---- 合并自 grantbatch_part3.go ----

// 本文件由 grantbatch.go 按职责拆分而来（原文件超 200 行硬上限）。
// 详细决策记录已移入知识库与提交说明。

// expiredBatch 一条待结算的过期批次（清算时用它做 CAS 幂等）
type expiredBatch struct {
	id     int64
	remain float64
}

// expireGrantBatchesInto 结算已到期的赠送批次，返回本次真实从余额扣掉的金额
// 详细决策记录已移入知识库与提交说明。
func (a *App) expireGrantBatchesInto(userID int) float64 {
	if userID <= 0 || a.DB == nil {
		return 0
	}
	// 阶段 6 迁移后旧入口关闭（grantbatch_legacy_consume=0）：旧批次只读，
	// 不再做过期清零/扣余额（否则迁移后分录已入账的额度会被二次扣减）
	if !a.GrantBatchLegacyConsumeEnabled() {
		return 0
	}
	now := a.Now()
	pend := make([]expiredBatch, 0, 4)
	for _, b := range a.GrantBatches(userID) {
		if b.ExpireAt == nil || b.Remain <= 0 || b.ExpireAt.After(now) {
			continue
		}
		pend = append(pend, expiredBatch{id: b.ID, remain: roundTo(b.Remain, 6)})
	}
	if len(pend) == 0 {
		return 0
	}
	before := a.SnapshotOf(userID)
	burned := 0.0
	err := a.DB.Tx(func(tx *mydb.Tx) error {
		sum := 0.0
		for _, p := range pend {
			affected, _, err := tx.Exec(
				"UPDATE user_grant_batches SET remain = 0 WHERE id = ? AND user_id = ? AND remain = ?",
				p.id, userID, formatFloatFixed(p.remain, 6))
			if err != nil {
				return err
			}
			if affected > 0 {
				sum = roundTo(sum+p.remain, 6)
			}
		}
		if sum <= 0 {
			return nil
		}
		if _, err := deductGrantedExpiryInTx(tx, userID, sum, false); err != nil {
			return err
		}
		burned = sum
		return nil
	})
	if err != nil {
		log.Printf("[billing] 赠送到期结算失败 user=%d 批次=%v: %v（未清零也未扣余额，下次读钱包会重试）",
			userID, pend, err)
		return 0
	}
	if burned <= 0 {
		return 0
	}
	// 事务外：同步「赠送到期时间」展示字段 + 补资金审计账本（旁路，失败只打日志）
	a.syncGrantedExpireAt(userID)
	a.AuditWrite(AuditEvent{
		UserID: userID, Type: AuditTypeGrantExp, Amount: -burned,
		Before: before, After: a.SnapshotOf(userID),
		Remark:   "赠送到期：" + FmtMoney(burned, 6) + " 元未使用额度失效（已从余额扣减）",
		Operator: "system", RefType: "grant_batch",
	})
	return burned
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
