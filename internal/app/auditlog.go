// 资金审计账本写入（balance_audit_logs）。
//
// 表结构见 auditschema.go。本文件只负责「怎么记」，不负责「什么时候记」——
// 调用点在各资金入口（签到 / 卡密兑换 / 管理员调整 / 额度互转）。
//
// 为什么模型调用消费不记在这里：
//   消费是高频事件（一次对话几十上百条），记进来就退化成第二个 balance_logs，
//   又把关键入账淹没了。消费明细在 balance_logs 里查，账本只回答
//   「他的钱是怎么进来的、怎么被拿走的（人为动作）」。
//
// 快照口径（重要）：
//   before 由调用方在变动**之前**读（读不到就传零值，本表不做推断）；
//   after 由本函数在变动**之后**读，保证记的是库里真实值，而不是
//   「before + amount」这种算出来的数——clamp、到期清零、FIFO 扣减都会
//   让实际结果偏离简单相加，算出来的快照会骗人。

package app

import (
	"log"
)

// BalanceSnapshot 某一时刻的余额构成（三项）
type BalanceSnapshot struct {
	Balance float64 // 总余额
	Granted float64 // 其中赠送
	Topup   float64 // 其中充值（= Balance - Granted，clamp ≥0）
}

// SnapshotOf 读某用户的余额快照（三项一次取齐，避免多次查询期间被并发改动）
//
// 用户不存在或读失败时返回零值：审计记录不该因为读不到余额就丢失，
// 记一条 0 快照比丢掉这条资金事件好（至少时间、类型、金额还在）。
func (a *App) SnapshotOf(userID int) BalanceSnapshot {
	if userID <= 0 {
		return BalanceSnapshot{}
	}
	row, err := a.DB.QueryRow(
		"SELECT balance, granted_balance FROM users WHERE id = ?", userID)
	if err != nil || row == nil {
		return BalanceSnapshot{}
	}
	balance := roundTo(floatOf(row, "balance"), 6)
	granted := roundTo(floatOf(row, "granted_balance"), 6)
	if granted < 0 {
		granted = 0
	}
	if granted > balance {
		granted = balance
	}
	return BalanceSnapshot{
		Balance: balance,
		Granted: granted,
		Topup:   roundTo(balance-granted, 6),
	}
}

// AuditEvent 一条待写入的审计事件
type AuditEvent struct {
	UserID  int
	Type    string // AuditTypeCheckin / Redeem / Adjust / Convert / GrantExp
	Amount  float64
	Before  BalanceSnapshot
	After   BalanceSnapshot
	ExpireAt string // 本次入账赠送的到期时间，无则空
	Remark  string
	Operator string
	RefType string
	RefID   string
	// BalanceLogID 对应 balance_logs.id（可选）
	BalanceLogID int64
	// CreatedAt 事件发生时间（"YYYY-MM-DD HH:MM:SS"）。
	// 空 = 用数据库 CURRENT_TIMESTAMP（实时事件）；
	// 回填历史时必须传原始流水时间，否则账本里所有历史事件都显示成迁移那一刻，
	// 排查时完全误导。
	CreatedAt string
}

// AuditWrite 写一条资金审计记录
//
// 失败只记日志不返回错误：审计是**旁路**，绝不能因为审计写失败
// 就让一笔已经成功的资金操作对外报错（那会让用户以为钱没到账）。
func (a *App) AuditWrite(ev AuditEvent) {
	if a.DB == nil || ev.UserID <= 0 || ev.Type == "" {
		return
	}
	var logID any
	if ev.BalanceLogID > 0 {
		logID = ev.BalanceLogID
	}
	var expire any
	if ev.ExpireAt != "" {
		expire = ev.ExpireAt
	}
	var err error
	if ev.CreatedAt != "" {
		// 回填历史：必须保留原始发生时间
		_, _, err = a.DB.Exec(
			`INSERT INTO balance_audit_logs
				(user_id, type, amount,
				 balance_before, granted_before, topup_before,
				 balance_after, granted_after, topup_after,
				 expire_at, remark, operator, ref_type, ref_id, balance_log_id, created_at)
			 VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
			ev.UserID, truncateString(ev.Type, 24), roundTo(ev.Amount, 6),
			ev.Before.Balance, ev.Before.Granted, ev.Before.Topup,
			ev.After.Balance, ev.After.Granted, ev.After.Topup,
			expire, truncateString(ev.Remark, 200), truncateString(ev.Operator, 50),
			truncateString(ev.RefType, 24), truncateString(ev.RefID, 64), logID,
			ev.CreatedAt)
	} else {
		_, _, err = a.DB.Exec(
			`INSERT INTO balance_audit_logs
				(user_id, type, amount,
				 balance_before, granted_before, topup_before,
				 balance_after, granted_after, topup_after,
				 expire_at, remark, operator, ref_type, ref_id, balance_log_id)
			 VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
			ev.UserID, truncateString(ev.Type, 24), roundTo(ev.Amount, 6),
			ev.Before.Balance, ev.Before.Granted, ev.Before.Topup,
			ev.After.Balance, ev.After.Granted, ev.After.Topup,
			expire, truncateString(ev.Remark, 200), truncateString(ev.Operator, 50),
			truncateString(ev.RefType, 24), truncateString(ev.RefID, 64), logID)
	}
	if err != nil {
		log.Printf("审计账本写入失败（user=%d type=%s）：%v", ev.UserID, ev.Type, err)
	}
}

// AuditWriteAfter 便捷封装：只传 before，after 由本函数现读
//
// 绝大多数调用点都是「先读 before → 做变动 → 记一笔」，
// 用这个封装可以避免每个调用点都手写一次 SnapshotOf。
func (a *App) AuditWriteAfter(userID int, typ string, amount float64, before BalanceSnapshot, remark, operator, refType, refID string) {
	a.AuditWrite(AuditEvent{
		UserID:   userID,
		Type:     typ,
		Amount:   amount,
		Before:   before,
		After:    a.SnapshotOf(userID),
		Remark:   remark,
		Operator: operator,
		RefType:  refType,
		RefID:    refID,
	})
}
