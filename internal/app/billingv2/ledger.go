// 不可变账本 ledger_entries：只增不改不删，冲正用反向分录（p6 §3.2）。
// ledger_entries: id, account_id, entry_type, amount_u(带符号), balance_after_u, frozen_delta_u, request_id, request_log_id,
// idempotency_key UNIQUE, ref_entry_id, meta_json, operator, created_at；索引 (account_id, created_at)、(request_id)、(entry_type, created_at)。
// amount_u 带符号 = 可用余额变动（入金类为正、hold 为 -预扣、hold_release 为 +预扣、settle 为 -(实际-预扣)、reversal 取反）；
// 恒有 available_u == SUM(amount_u) 且 available_u + frozen_u == SUM(amount_u + frozen_delta_u)；幂等靠 idempotency_key 唯一索引。详见 ADR 0006 §2。
package billingv2

import (
	"errors"
	"fmt"
	"strings"
)

// 分录类型
const (
	EntryRecharge     = "recharge"
	EntryGrant        = "grant"
	EntryHold         = "hold"
	EntryHoldRelease  = "hold_release"
	EntrySettle       = "settle"
	EntryRefund       = "refund"
	EntryAdjust       = "adjust"
	EntryReversal     = "reversal"
	EntryPlanPurchase = "plan_purchase"
	EntryPlanConsume  = "plan_consume"
	EntryPlanExpire   = "plan_expire"
	EntryPlanRefund   = "plan_refund"
)

// IsValidEntryType 分录类型白名单校验（写入前拦住拼写错误）
func IsValidEntryType(t string) bool {
	switch t {
	case EntryRecharge, EntryGrant, EntryHold, EntryHoldRelease, EntrySettle,
		EntryRefund, EntryAdjust, EntryReversal, EntryPlanPurchase,
		EntryPlanConsume, EntryPlanExpire, EntryPlanRefund:
		return true
	}
	return false
}

// Entry 账本分录（不可变）
type Entry struct {
	ID             int64  `json:"id"`
	AccountID      int64  `json:"account_id"`
	EntryType      string `json:"entry_type"`
	AmountU        int64  `json:"amount_u"`
	BalanceAfterU  int64  `json:"balance_after_u"`
	FrozenDeltaU   int64  `json:"frozen_delta_u"`
	RequestID      string `json:"request_id,omitempty"`
	RequestLogID   int64  `json:"request_log_id,omitempty"`
	IdempotencyKey string `json:"idempotency_key"`
	RefEntryID     int64  `json:"ref_entry_id,omitempty"`
	MetaJSON       string `json:"meta_json,omitempty"`
	Operator       string `json:"operator,omitempty"`
	CreatedAt      int64  `json:"created_at"`
}

const sqlLedgerInsert = "INSERT INTO ledger_entries " +
	"(account_id, entry_type, amount_u, balance_after_u, frozen_delta_u, request_id, request_log_id, " +
	"idempotency_key, ref_entry_id, meta_json, operator, created_at) " +
	"VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, FROM_UNIXTIME(?))"

const sqlLedgerByKey = "SELECT id, account_id, entry_type, amount_u, balance_after_u, frozen_delta_u, " +
	"request_id, request_log_id, idempotency_key, ref_entry_id, meta_json, operator, UNIX_TIMESTAMP(created_at) AS created_at " +
	"FROM ledger_entries WHERE idempotency_key = ?"

const sqlLedgerByID = "SELECT id, account_id, entry_type, amount_u, balance_after_u, frozen_delta_u, " +
	"request_id, request_log_id, idempotency_key, ref_entry_id, meta_json, operator, UNIX_TIMESTAMP(created_at) AS created_at " +
	"FROM ledger_entries WHERE id = ?"

const sqlLedgerByRequest = "SELECT id, account_id, entry_type, amount_u, balance_after_u, frozen_delta_u, " +
	"request_id, request_log_id, idempotency_key, ref_entry_id, meta_json, operator, UNIX_TIMESTAMP(created_at) AS created_at " +
	"FROM ledger_entries WHERE request_id = ? ORDER BY id ASC"

const sqlLedgerByAccount = "SELECT id, account_id, entry_type, amount_u, balance_after_u, frozen_delta_u, " +
	"request_id, request_log_id, idempotency_key, ref_entry_id, meta_json, operator, UNIX_TIMESTAMP(created_at) AS created_at " +
	"FROM ledger_entries WHERE account_id = ? ORDER BY id DESC LIMIT ?"

const sqlLedgerSumByAccount = "SELECT COALESCE(SUM(amount_u + frozen_delta_u), 0) AS total FROM ledger_entries WHERE account_id = ?"

const sqlLedgerCountByRef = "SELECT COUNT(*) AS n FROM ledger_entries WHERE ref_entry_id = ? AND entry_type = 'reversal'"

// LedgerInput 写入分录的入参（tx 内调用方已确定 balance_after 与 frozen_delta）
type LedgerInput struct {
	AccountID      int64
	EntryType      string
	AmountU        int64
	BalanceAfterU  int64
	FrozenDeltaU   int64
	RequestID      string
	RequestLogID   int64
	IdempotencyKey string
	RefEntryID     int64
	MetaJSON       string
	Operator       string
	CreatedAt      int64
}

func entryFromRow(row map[string]any) *Entry {
	if row == nil {
		return nil
	}
	e := &Entry{
		ID:             valInt(row, "id"),
		AccountID:      valInt(row, "account_id"),
		EntryType:      valStr(row, "entry_type"),
		AmountU:        valInt(row, "amount_u"),
		BalanceAfterU:  valInt(row, "balance_after_u"),
		FrozenDeltaU:   valInt(row, "frozen_delta_u"),
		RequestID:      valStr(row, "request_id"),
		RequestLogID:   valInt(row, "request_log_id"),
		IdempotencyKey: valStr(row, "idempotency_key"),
		RefEntryID:     valInt(row, "ref_entry_id"),
		MetaJSON:       valStr(row, "meta_json"),
		Operator:       valStr(row, "operator"),
		CreatedAt:      valInt(row, "created_at"),
	}
	return e
}

// isDupKeyErr 判断 MySQL 1062 唯一约束冲突。
//
// MySQL 1062 是唯一键冲突；mydb 的 Err 暴露 Code 字段。内存实现直接返回
// ErrDuplicateKey，这里也认。兜底按错误文本匹配（不同驱动/包装层）。
func isDupKeyErr(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, ErrDuplicateKey) || codeOf(err) == 1062 {
		return true
	}
	return strings.Contains(err.Error(), "Duplicate entry")
}

// InsertTx 事务内写一条分录（只增）。
//
// created=true 新写入（e 为含自增 id 的完整分录）；created=false 表示 idempotency_key 已存在（e 为已有分录），
// 本次没有任何行变化、上层必须回滚——故 PreHold/Settle/Release 一律「先查 key（ledgerExistsTx），不存在才改余额并插入」；
// 并发竞态撞唯一索引时本函数返回专用错误，让上层整事务回滚后重放。详见 ADR 0006 §2。
func (s *Store) insertEntryTx(tx Tx, in LedgerInput) (*Entry, bool, error) {
	if in.IdempotencyKey == "" {
		return nil, false, fmt.Errorf("%w: idempotency_key 为空", ErrInvalid)
	}
	if !IsValidEntryType(in.EntryType) {
		return nil, false, fmt.Errorf("%w: entry_type %q", ErrInvalid, in.EntryType)
	}
	if in.CreatedAt == 0 {
		in.CreatedAt = s.nowUnix()
	}
	if _, _, err := tx.Exec(sqlLedgerInsert,
		in.AccountID, in.EntryType, in.AmountU, in.BalanceAfterU, in.FrozenDeltaU,
		in.RequestID, in.RequestLogID, in.IdempotencyKey, in.RefEntryID,
		in.MetaJSON, in.Operator, in.CreatedAt); err != nil {
		if isDupKeyErr(err) {
			// 并发同 key 竞态：返回 sentinel 让上层回滚整个事务后重放。
			// （INSERT 失败已把 MySQL 事务标记为需回滚，不能继续查。）
			return nil, false, ErrDuplicateKey
		}
		return nil, false, err
	}
	e, err := s.ledgerByKeyTx(tx, in.IdempotencyKey)
	if err != nil {
		return nil, false, err
	}
	return e, true, nil
}

// ledgerExistsTx 查幂等键是否已存在（事务内）。
func (s *Store) ledgerExistsTx(tx Tx, key string) (*Entry, bool, error) {
	row, err := tx.QueryRow(sqlLedgerByKey, key)
	if err != nil {
		if fuzzyNoRows(err) {
			return nil, false, nil
		}
		return nil, false, err
	}
	return entryFromRow(row), true, nil
}

func (s *Store) ledgerByKeyTx(tx Tx, key string) (*Entry, error) {
	row, err := tx.QueryRow(sqlLedgerByKey, key)
	if err != nil {
		if fuzzyNoRows(err) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	return entryFromRow(row), nil
}

// GetEntry 按 id 查分录。
func (s *Store) GetEntry(entryID int64) (*Entry, error) {
	if s == nil || s.db == nil {
		return nil, errors.New("billingv2: store 未初始化")
	}
	rows, err := s.db.Query(sqlLedgerByID, entryID)
	if err != nil {
		return nil, err
	}
	if len(rows) == 0 {
		return nil, ErrNotFound
	}
	return entryFromRow(rows[0]), nil
}

// GetEntryByKey 按幂等键查分录（不存在返回 ErrNotFound）。
func (s *Store) GetEntryByKey(key string) (*Entry, error) {
	if s == nil || s.db == nil {
		return nil, errors.New("billingv2: store 未初始化")
	}
	rows, err := s.db.Query(sqlLedgerByKey, key)
	if err != nil {
		return nil, err
	}
	if len(rows) == 0 {
		return nil, ErrNotFound
	}
	return entryFromRow(rows[0]), nil
}

// EntriesByRequest 查某请求的全部分录（按 id 升序）。
func (s *Store) EntriesByRequest(requestID string) ([]*Entry, error) {
	if s == nil || s.db == nil {
		return nil, errors.New("billingv2: store 未初始化")
	}
	rows, err := s.db.Query(sqlLedgerByRequest, requestID)
	if err != nil {
		return nil, err
	}
	out := make([]*Entry, 0, len(rows))
	for _, r := range rows {
		out = append(out, entryFromRow(r))
	}
	return out, nil
}

// EntriesByAccount 查某账户最近 limit 条分录（id 降序）。
func (s *Store) EntriesByAccount(accountID int64, limit int) ([]*Entry, error) {
	if s == nil || s.db == nil {
		return nil, errors.New("billingv2: store 未初始化")
	}
	if limit <= 0 || limit > 1000 {
		limit = 100
	}
	rows, err := s.db.Query(sqlLedgerByAccount, accountID, limit)
	if err != nil {
		return nil, err
	}
	out := make([]*Entry, 0, len(rows))
	for _, r := range rows {
		out = append(out, entryFromRow(r))
	}
	return out, nil
}

// ReversalCountTx 某分录已存在的冲正分录数（事务内查，防重复冲正）。
func (s *Store) reversalCountTx(tx Tx, entryID int64) (int64, error) {
	row, err := tx.QueryRow(sqlLedgerCountByRef, entryID)
	if err != nil {
		if fuzzyNoRows(err) {
			return 0, nil
		}
		return 0, err
	}
	return valInt(row, "n"), nil
}

// AccountLedgerSum 账户全部账本净额（SUM(amount_u + frozen_delta_u)），用于对账
// （available + frozen == 该值）。
func (s *Store) AccountLedgerSum(accountID int64) (int64, error) {
	if s == nil || s.db == nil {
		return 0, errors.New("billingv2: store 未初始化")
	}
	rows, err := s.db.Query(sqlLedgerSumByAccount, accountID)
	if err != nil {
		return 0, err
	}
	if len(rows) == 0 {
		return 0, nil
	}
	return valInt(rows[0], "total"), nil
}

// CheckAccountBalances 计算所有已存在的「账户」，逐个核对
// available_u + frozen_u == SUM(amount_u + frozen_delta_u)。
// 返回不一致列表；空表示一致。
func (s *Store) CheckAccountBalances() ([]BalanceMismatch, error) {
	if s == nil || s.db == nil {
		return nil, errors.New("billingv2: store 未初始化")
	}
	rows, err := s.db.Query("SELECT id, available_u, frozen_u FROM money_accounts ORDER BY id ASC")
	if err != nil {
		return nil, err
	}
	var out []BalanceMismatch
	for _, r := range rows {
		acc := accountFromRow(r)
		sum, err := s.AccountLedgerSum(acc.ID)
		if err != nil {
			return nil, err
		}
		if acc.TotalU() != sum {
			out = append(out, BalanceMismatch{
				AccountID: acc.ID, AccountTotalU: acc.TotalU(), LedgerSumU: sum,
			})
		}
	}
	return out, nil
}

// AdjustInput 账户级入金/调整入参（充值 recharge、赠送 grant、退款 refund、
// 管理员调整 adjust 等「不涉及冻结」的总资产变动）。
type AdjustInput struct {
	AccountID      int64
	EntryType      string // recharge/grant/refund/adjust/plan_purchase/plan_refund/plan_expire
	AmountU        int64  // 带符号：入金为正，扣减为负
	IdempotencyKey string
	RequestID      string
	MetaJSON       string
	Operator       string
}

// Adjust 给账户入金或调整（不涉及冻结），幂等：key 已存在则返回已有分录
// （Created=false）且不改余额。
//
// amountU 为正：available += amount；为负（仅 adjust/plan_expire 等）：
// available -= |amount|（允许扣成负数由调用方决定，本函数不拦）。
func (s *Store) Adjust(in AdjustInput) (*Entry, bool, error) {
	if in.IdempotencyKey == "" {
		return nil, false, fmt.Errorf("%w: idempotency_key 为空", ErrInvalid)
	}
	if !IsValidEntryType(in.EntryType) {
		return nil, false, fmt.Errorf("%w: entry_type %q", ErrInvalid, in.EntryType)
	}
	if s == nil || s.db == nil {
		return nil, false, errors.New("billingv2: store 未初始化")
	}
	res, created, err := s.adjustOnce(in)
	if errors.Is(err, ErrDuplicateKey) {
		return s.adjustOnce(in)
	}
	return res, created, err
}

func (s *Store) adjustOnce(in AdjustInput) (*Entry, bool, error) {
	var out *Entry
	var created bool
	err := s.db.Tx(func(tx Tx) error {
		if _, exists, err := s.ledgerExistsTx(tx, in.IdempotencyKey); err != nil {
			return err
		} else if exists {
			e, err := s.ledgerByKeyTx(tx, in.IdempotencyKey)
			if err != nil {
				return err
			}
			out, created = e, false
			return nil
		}
		acc, err := s.accountLockTx(tx, in.AccountID)
		if err != nil {
			return err
		}
		now := s.nowUnix()
		if in.AmountU != 0 {
			affected, _, err := tx.Exec(
				"UPDATE money_accounts SET available_u = available_u + ?, version = version + 1, updated_at = FROM_UNIXTIME(?) WHERE id = ?",
				in.AmountU, now, in.AccountID)
			if err != nil {
				return err
			}
			if affected == 0 {
				return ErrNotFound
			}
		}
		e, c, err := s.insertEntryTx(tx, LedgerInput{
			AccountID:      in.AccountID,
			EntryType:      in.EntryType,
			AmountU:        in.AmountU,
			BalanceAfterU:  acc.AvailableU + in.AmountU,
			FrozenDeltaU:   0,
			RequestID:      in.RequestID,
			IdempotencyKey: in.IdempotencyKey,
			MetaJSON:       in.MetaJSON,
			Operator:       in.Operator,
			CreatedAt:      now,
		})
		if err != nil {
			return err
		}
		out, created = e, c
		return nil
	})
	if err != nil {
		return nil, false, err
	}
	return out, created, nil
}

// BalanceMismatch 对账不一致项（账户余额 vs 账本净额）。
type BalanceMismatch struct {
	AccountID     int64
	AccountTotalU int64
	LedgerSumU    int64
}
