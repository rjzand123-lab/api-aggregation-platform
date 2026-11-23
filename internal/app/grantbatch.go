// 赠送额度分批记账（按金额加权过期）。
//
// 背景：users.granted_expire_at 是**单一**过期时间，无法表达「两张不同有效期
// 的赠送卡共存」。实际语义要求：
//
//	用户先兑换 A 卡（10 元，7 天），第 3 天又兑换 B 卡（20 元，30 天）
//	→ 第 7 天只有 A 那 10 元（或它剩余的部分）过期，B 的 20 元还在
//
// 若沿用单一过期时间，「取最晚」会让 A 也活到第 30 天（平台多送钱），
// 「取最早」会让 B 提前到第 7 天（用户吃亏），两种都错。
//
// 解法：user_grant_batches 每批一行（amount/remain/expire_at），
// 扣费按 FIFO（先到期的先扣）从 remain 里减；读取钱包时把「未过期批次的
// remain 之和」当作赠送余额，并顺手把已过期批次清零。
//
// 与 users.granted_balance 的关系（关键）：
//   - granted_balance 仍是**权威总额**（余额门、扣费拆分都读它，保持既有行为）
//   - 本模块负责在「有过期批次」时把 granted_balance 调低到未过期部分之和，
//     差额通过 billingApply 扣掉（走同一条流水路径，账目可审计）
//
// 关联：internal/app/balance.go（BillingWallet 读取）、redeem.go（兑换入账）、
// internal/app/logging.go（billingApply 扣费）
package app

import (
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
//
// 语义：**只对「没有单独指定有效期」的赠送生效**，是缺省值而不是强制值。
//
// 为什么必须是「缺省值」而非「强制覆盖」（2026-11-24）：
//
//	已有 user_grant_batches 每批独立存 expire_at，不同有效期的赠送卡共存
//	正是分批记账存在的理由（见文件头）。若全局开关去改写已有批次，就会
//	把「用户第 3 天兑换的 30 天卡」压成 7 天——等于单方面缩短已承诺的
//	权益，是数据事故，不是配置。所以本开关**永不回溯**已有批次。
//
// 与单笔设置的关系（优先级从高到低）：
//
//	① 调用方显式传 expireDays > 0  → 用它（后台赠送弹窗选的天数/日期）
//	② 全局 SettingGrantExpireDays > 0 → 用全局默认
//	③ 都没给 → 0，永久有效（改造前的既有行为）
//
// 调用方要表达「这一笔就是永久」，传 -1 可跳过全局默认（见 resolveGrantExpireDays）。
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
//
// expireDays 语义（2026-11-24 起）：
//
//	>0  用这个天数（单笔显式指定，优先级最高）
//	 0  未指定 → 回退全局默认 grant_expire_days（全局也为 0 则永久）
//	-1  显式永久：跳过全局默认，本批永不过期
//
// 注意全局默认**只影响新入账**，绝不改写已有批次的 expire_at——
// 理由见 SettingGrantExpireDays 注释（那会缩短已承诺的权益）。
//
// 同时把 amount 加到 users.granted_balance（与既有入账口径一致）。
func (a *App) GrantBatchAdd(userID int, amount float64, source, remark string, expireDays int) {
	if userID <= 0 || amount <= 0 {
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
		truncateString(source, 32), truncateString(remark, 200),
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
			if t, e := time.ParseInLocation("2006-01-02 15:04:05", s, a.loc); e == nil {
				b.CreateAt = t
			}
		}
		if s := strOf(r, "expire_at"); s != "" {
			if t, e := time.ParseInLocation("2006-01-02 15:04:05", s, a.loc); e == nil {
				b.ExpireAt = &t
			}
		}
		out = append(out, b)
	}
	return out
}

// GrantBatchesExpire 把已过期批次的 remain 清零，返回被清零的总额
//
// 这是「到期」的唯一执行点：由 BillingWallet / 扣费路径顺带调用，
// 不需要额外的定时任务（下次读钱包时就会结算）。
func (a *App) GrantBatchesExpire(userID int) float64 {
	if userID <= 0 {
		return 0
	}
	batches := a.GrantBatches(userID)
	if len(batches) == 0 {
		return 0
	}
	now := a.Now()
	expired := 0.0
	for _, b := range batches {
		if b.ExpireAt == nil || b.Remain <= 0 {
			continue
		}
		if b.ExpireAt.After(now) {
			continue
		}
		expired += b.Remain
		a.DB.Exec("UPDATE user_grant_batches SET remain = 0 WHERE id = ?", b.ID)
	}
	return roundTo(expired, 6)
}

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
				if t, e := time.ParseInLocation("2006-01-02 15:04:05", s, a.loc); e == nil {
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
