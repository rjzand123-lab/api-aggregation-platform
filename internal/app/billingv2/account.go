// 资金账户 money_accounts：可用/冻结余额读写与条件冻结（p6 §3.2）。
// money_accounts: id, owner_type('user'|'pool'|'platform'), owner_id, available_u int64, frozen_u int64,
// version int, updated_at; UNIQUE (owner_type, owner_id)。均为 µ 元 int64；
// 不变量：available_u + frozen_u == SUM(ledger_entries.amount_u)（按账户）。
package billingv2

import (
	"errors"
	"fmt"
	"time"
)

// OwnerType 账户归属类型
const (
	OwnerUser     = "user"
	OwnerPool     = "pool"
	OwnerPlatform = "platform"
)

// Account 资金账户
type Account struct {
	ID         int64
	OwnerType  string
	OwnerID    int64
	AvailableU int64
	FrozenU    int64
	Version    int64
	UpdatedAt  time.Time
}

// TotalU 账户总余额（可用 + 冻结）
func (a *Account) TotalU() int64 { return a.AvailableU + a.FrozenU }

// 条件冻结 SQL（PreHold 使用）：可用不足则影响 0 行，由调用方判断
//
// 参数顺序与 SQL 占位符一一对应：amount, amount, now, id, amount。
const sqlAccountFreeze = "UPDATE money_accounts SET frozen_u = frozen_u + ?, available_u = available_u - ?, version = version + 1, updated_at = FROM_UNIXTIME(?) WHERE id = ? AND available_u >= ?"

// 退冻结差额 SQL（结算少扣 / 结算多扣 / 释放）：frozen 减、available 加
const sqlAccountUnfreeze = "UPDATE money_accounts SET frozen_u = frozen_u - ?, available_u = available_u + ?, version = version + 1, updated_at = FROM_UNIXTIME(?) WHERE id = ? AND frozen_u >= ?"

// sqlAccountGet 取单账户（事务内用）
const sqlAccountGet = "SELECT id, owner_type, owner_id, available_u, frozen_u, version, UNIX_TIMESTAMP(updated_at) AS updated_at FROM money_accounts WHERE id = ?"

// sqlAccountGetLocked 在事务内锁定账户，读取最新余额。
const sqlAccountGetLocked = "SELECT id, owner_type, owner_id, available_u, frozen_u, version, UNIX_TIMESTAMP(updated_at) AS updated_at FROM money_accounts WHERE id = ? FOR UPDATE"

// sqlAccountByOwner 按归属取账户
const sqlAccountByOwner = "SELECT id, owner_type, owner_id, available_u, frozen_u, version, UNIX_TIMESTAMP(updated_at) AS updated_at FROM money_accounts WHERE owner_type = ? AND owner_id = ?"

// sqlAccountEnsure 幂等确保账户存在（INSERT IGNORE），返回账户 id
const sqlAccountEnsure = "INSERT IGNORE INTO money_accounts (owner_type, owner_id, available_u, frozen_u, version, updated_at) VALUES (?, ?, 0, 0, 0, FROM_UNIXTIME(?))"

func accountFromRow(row map[string]any) *Account {
	if row == nil {
		return nil
	}
	a := &Account{
		ID:         valInt(row, "id"),
		OwnerType:  valStr(row, "owner_type"),
		OwnerID:    valInt(row, "owner_id"),
		AvailableU: valInt(row, "available_u"),
		FrozenU:    valInt(row, "frozen_u"),
		Version:    valInt(row, "version"),
	}
	if ts, ok := row["updated_at"]; ok && ts != nil {
		a.UpdatedAt = parseTimeAny(ts)
	}
	return a
}

// parseTimeAny 把时间列值（Unix 秒 int64 或字符串）还原为 time.Time
func parseTimeAny(v any) time.Time {
	switch x := v.(type) {
	case int64:
		return time.Unix(x, 0).UTC()
	case int:
		return time.Unix(int64(x), 0).UTC()
	case string:
		if t, err := time.Parse("2006-01-02 15:04:05", x); err == nil {
			return t
		}
	case time.Time:
		return x
	}
	return time.Time{}
}

// EnsureAccount 幂等确保账户存在并返回账户（owner_type, owner_id 唯一）。
//
// 用于迁移期给每个用户建账户；已存在则原样返回。
func (s *Store) EnsureAccount(ownerType string, ownerID int64) (*Account, error) {
	if s == nil || s.db == nil {
		return nil, errors.New("billingv2: store 未初始化")
	}
	if ownerType == "" {
		return nil, fmt.Errorf("%w: owner_type 为空", ErrInvalid)
	}
	now := s.nowUnix()
	var out *Account
	err := s.db.Tx(func(tx Tx) error {
		if _, _, err := tx.Exec(sqlAccountEnsure, ownerType, ownerID, now); err != nil {
			return err
		}
		row, err := tx.QueryRow(sqlAccountByOwner, ownerType, ownerID)
		if err != nil {
			return err
		}
		out = accountFromRow(row)
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// GetAccount 按账户 id 查询（不存在返回 ErrNotFound）。
func (s *Store) GetAccount(accountID int64) (*Account, error) {
	if s == nil || s.db == nil {
		return nil, errors.New("billingv2: store 未初始化")
	}
	rows, err := s.db.Query(sqlAccountGet, accountID)
	if err != nil {
		return nil, err
	}
	if len(rows) == 0 {
		return nil, ErrNotFound
	}
	return accountFromRow(rows[0]), nil
}

// GetAccountByOwner 按归属查询（不存在返回 ErrNotFound）。
func (s *Store) GetAccountByOwner(ownerType string, ownerID int64) (*Account, error) {
	if s == nil || s.db == nil {
		return nil, errors.New("billingv2: store 未初始化")
	}
	rows, err := s.db.Query(sqlAccountByOwner, ownerType, ownerID)
	if err != nil {
		return nil, err
	}
	if len(rows) == 0 {
		return nil, ErrNotFound
	}
	return accountFromRow(rows[0]), nil
}

// freezeTx 事务内原子冻结：available >= amount 才成功，否则 ErrInsufficientBalance。
//
// 这是 hold.go PreHold 的底层步骤；Freeze 是其独立事务入口，便于账户级测试与
// 将来的其他冻结场景。
func (s *Store) freezeTx(tx Tx, accountID, amountU int64) error {
	if amountU < 0 {
		return fmt.Errorf("%w: 冻结金额为负 %d", ErrInvalid, amountU)
	}
	affected, _, err := tx.Exec(sqlAccountFreeze, amountU, amountU, s.nowUnix(), accountID, amountU)
	if err != nil {
		return err
	}
	if affected == 0 {
		return ErrInsufficientBalance
	}
	return nil
}

// unfreezeTx 退冻结：frozen 减 amount、available 加 amount。
//
// 条件 frozen_u >= amount 防止越退；不满足说明账本已被破坏，返回错误。
func (s *Store) unfreezeTx(tx Tx, accountID, amountU int64) error {
	if amountU < 0 {
		return fmt.Errorf("%w: 解冻金额为负 %d", ErrInvalid, amountU)
	}
	affected, _, err := tx.Exec(sqlAccountUnfreeze, amountU, amountU, s.nowUnix(), accountID, amountU)
	if err != nil {
		return err
	}
	if affected == 0 {
		return fmt.Errorf("%w: 账户 %d 冻结不足，无法解冻 %d", ErrConflict, accountID, amountU)
	}
	return nil
}

// unfreezeAndDebitTx 结算释放：frozen 减 holdU，available 加 holdU 再减 actualU
//
// 即 available 净变 = actualU - holdU，frozen 净变 = -holdU（holdU 可大于
// actualU：多扣的差额已通过 freezeAllowNegativeTx/freezeTx 提前补入冻结）。
// 用单个原子 UPDATE 完成，避免「先解冻再扣款」中间态被并发读到。
func (s *Store) unfreezeAndDebitTx(tx Tx, accountID, holdU, actualU int64) error {
	affected, _, err := tx.Exec(
		"UPDATE money_accounts SET frozen_u = frozen_u - ?, available_u = available_u + ? - ?, version = version + 1, updated_at = FROM_UNIXTIME(?) WHERE id = ? AND frozen_u >= ?",
		holdU, holdU, actualU, s.nowUnix(), accountID, holdU)
	if err != nil {
		return err
	}
	if affected == 0 {
		return fmt.Errorf("%w: 账户 %d 冻结不足，无法结算（解冻 %d）", ErrConflict, accountID, holdU)
	}
	return nil
}

// Freeze 账户级原子冻结（独立事务的便捷入口）。
func (s *Store) Freeze(accountID, amountU int64) error {
	if s == nil || s.db == nil {
		return errors.New("billingv2: store 未初始化")
	}
	return s.db.Tx(func(tx Tx) error { return s.freezeTx(tx, accountID, amountU) })
}

// Unfreeze 账户级解冻。
func (s *Store) Unfreeze(accountID, amountU int64) error {
	if s == nil || s.db == nil {
		return errors.New("billingv2: store 未初始化")
	}
	return s.db.Tx(func(tx Tx) error { return s.unfreezeTx(tx, accountID, amountU) })
}

// accountLockTx 事务内取账户并加行锁（SELECT ... FOR UPDATE）。
func (s *Store) accountLockTx(tx Tx, accountID int64) (*Account, error) {
	row, err := tx.QueryRow(sqlAccountGetLocked, accountID)
	if err != nil {
		if fuzzyNoRows(err) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	return accountFromRow(row), nil
}
