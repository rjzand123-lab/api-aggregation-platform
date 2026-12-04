// 本文件由 grantbatch.go 按职责拆分而来（原文件超 200 行硬上限）。
package app

import (
	"time"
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
// 扣不动（批次总量不足）时按可用量扣，剩余由调用方继续从充值余额里扣。
func (a *App) GrantBatchesConsume(userID int, want float64) float64 {
	if userID <= 0 || want <= 0 {
		return 0
	}
	now := a.Now()
	left := roundTo(want, 6)
	done := 0.0
	for _, b := range a.GrantBatches(userID) {
		if left <= 0 {
			break
		}
		if b.Remain <= 0 {
			continue
		}
		if b.ExpireAt != nil && !b.ExpireAt.After(now) {
			continue // 已过期，不参与扣减（由 GrantBatchesExpire 清零）
		}
		take := b.Remain
		if take > left {
			take = left
		}
		a.DB.Exec("UPDATE user_grant_batches SET remain = GREATEST(0, remain - ?) WHERE id = ?", take, b.ID)
		left = roundTo(left-take, 6)
		done = roundTo(done+take, 6)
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

// GrantBatchMigrateLegacy 历史数据迁移：把既有「未使用赠送卡 + 现有赠送余额」补成批次
//
// 迁移规则（按需求：现有未使用充值为赠送的卡密按默认 7 天倒计时）：
//  1. 历史上已兑换（status=1, kind=1）但没有批次记录的卡密 → 按默认 7 天补一条批次
//  2. 用户当前 granted_balance 若大于批次 remain 之和（差额来自旧版本的无批次入账），
//     把差额补成一条「永不过期」的批次，避免这部分赠送被误清零
//
// 幂等：靠「是否已有该卡密 remark 的批次」与「差额 > 0」两个条件保证重复执行无副作用。
func (a *App) GrantBatchMigrateLegacy() {
	// ① 已兑换的赠送卡密 → 补批次
	rows, err := a.DB.Query(
		`SELECT r.code, r.amount, r.used_by, r.used_at
		 FROM redeem_codes r
		 WHERE r.status = 1 AND r.kind = 1 AND r.used_by IS NOT NULL
		   AND r.grant_expire_days > 0`)
	if err == nil {
		for _, r := range rows {
			uid := intOf(r, "used_by")
			code := strOf(r, "code")
			if uid <= 0 || code == "" {
				continue
			}
			remark := "卡密兑换 " + code
			// 已有同 remark 的批次 → 跳过（幂等）
			exist, _ := a.DB.QueryRow(
				"SELECT id FROM user_grant_batches WHERE user_id = ? AND remark = ? LIMIT 1", uid, remark)
			if exist != nil {
				continue
			}
			days := intOf(r, "grant_expire_days")
			if days <= 0 {
				days = 7
			}
			// 过期时间以**兑换时刻**为基准（不是现在）：迁移不能凭空延长有效期
			base := a.Now()
			if s := strOf(r, "used_at"); s != "" {
				if t, e := time.ParseInLocation("2006-01-02 15:04:05", s, a.locOrUTC()); e == nil {
					base = t
				}
			}
			expire := base.AddDate(0, 0, days)
			remain := roundTo(floatOf(r, "amount"), 6)
			// 已过期的历史卡密：remain 直接写 0（表示这批已经不能用了）
			if !expire.After(a.Now()) {
				remain = 0
			}
			a.DB.Exec(
				`INSERT INTO user_grant_batches (user_id, amount, remain, source, remark, created_at, expire_at)
				 VALUES (?, ?, ?, ?, ?, ?, ?)`,
				uid, roundTo(floatOf(r, "amount"), 6), remain, GrantBatchSourceRedeem, remark,
				base.Format("2006-01-02 15:04:05"), expire.Format("2006-01-02 15:04:05"))
		}
	}

	// ② 现有 granted_balance 与批次之和的差额 → 补一条永不过期批次
	urows, err := a.DB.Query("SELECT id, granted_balance FROM users WHERE granted_balance > 0")
	if err != nil {
		return
	}
	for _, u := range urows {
		uid := intOf(u, "id")
		granted := roundTo(floatOf(u, "granted_balance"), 6)
		if uid <= 0 || granted <= 0 {
			continue
		}
		sum := a.GrantRemainSum(uid)
		diff := roundTo(granted-sum, 6)
		if diff <= 0.000001 {
			continue
		}
		a.DB.Exec(
			`INSERT INTO user_grant_batches (user_id, amount, remain, source, remark, created_at, expire_at)
			 VALUES (?, ?, ?, ?, ?, ?, NULL)`,
			uid, diff, diff, GrantBatchSourceGrant, "历史赠送余额迁移（永不过期）",
			a.Now().Format("2006-01-02 15:04:05"))
	}
}