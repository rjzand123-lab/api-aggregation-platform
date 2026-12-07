// 历史赠送数据的一次性补批次迁移（2026-11-23，2026-12-07 从
// grantbatch_part2.go 按职责拆出：那个文件只该管每次扣费都要走的读与扣减）。
//
// 调用点：migrate_part3.go 的 RunMigrations（结构迁移全部成功后跑一次）。
package app

import (
	"time"
)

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
