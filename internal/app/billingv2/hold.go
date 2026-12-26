// 预扣/结算/释放/冲正（holds）：p6-billing-tokenplan §3.3、§4.2。
// 状态机：active ──Settle──▶ settled；active ──Release──▶ released；active ──过期恢复──▶ released（recover.go 扫描）；
// settled ──Reverse──▶ reversed。金额全部 int64 µ 元：hold 只冻结不扣减（available → frozen），Settle 按真实费用把冻结
// 转实扣并退差额，Release 全额退冻结；恒等式 available_u == SUM(amount_u)、available_u + frozen_u == SUM(amount_u + frozen_delta_u)。
// 幂等键 hold:<reqID>/settle:<reqID>/release:<reqID>/reversal:<entryID>；记账符号、幂等重放与并发规则见 ADR 0006 §4。
package billingv2

import (
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"time"
)

// ErrInsufficientBalance 余额不足（billing_enforce 开启且余额不够预扣/补扣时返回）。
var ErrInsufficientBalance = errors.New("billingv2: 余额不足")

// Hold 预扣单
type Hold struct {
	ID          int64  `json:"id"`
	RequestID   string `json:"request_id"`
	AccountID   int64  `json:"account_id"`
	AmountU     int64  `json:"amount_u"`
	EstimatedU  int64  `json:"estimated_u"`
	ActualU     int64  `json:"actual_u"`
	HasActual   bool   `json:"has_actual"`
	Status      string `json:"status"`
	Reason      string `json:"reason,omitempty"`
	CreatedAt   int64  `json:"created_at"`
	UpdatedAt   int64  `json:"updated_at"`
	ExpiresAt   int64  `json:"expires_at"`
	LeaseOwner  string `json:"lease_owner,omitempty"`
	LeaseUntil  int64  `json:"lease_until,omitempty"`
	SettleEntry int64  `json:"settle_entry_id,omitempty"`
}

// defaultHoldTTL 预扣默认过期时间：崩溃恢复 Worker 据此判定孤儿 hold。
const defaultHoldTTL = time.Hour

// 预扣 SQL
const sqlHoldInsert = "INSERT INTO holds " +
	"(request_id, account_id, amount_u, estimated_u, actual_u, has_actual, status, reason, created_at, updated_at, expires_at, lease_owner, lease_until, settle_entry_id) " +
	"VALUES (?, ?, ?, ?, NULL, 0, 'active', '', FROM_UNIXTIME(?), FROM_UNIXTIME(?), FROM_UNIXTIME(?), '', NULL, 0)"

const sqlHoldByRequest = "SELECT id, request_id, account_id, amount_u, estimated_u, actual_u, has_actual, status, reason, " +
	"UNIX_TIMESTAMP(created_at) AS created_at, UNIX_TIMESTAMP(updated_at) AS updated_at, UNIX_TIMESTAMP(expires_at) AS expires_at, lease_owner, UNIX_TIMESTAMP(lease_until) AS lease_until, settle_entry_id FROM holds WHERE request_id = ?"

// 结算第一步：只有 active 才能推进（条件更新影响 0 行 → 已被结算/释放/过期）
// 这一步排在做分录之前，保证冲突时事务内还没写任何分录。
const sqlHoldSettle = "UPDATE holds SET status = 'settled', actual_u = ?, has_actual = 1, updated_at = FROM_UNIXTIME(?) " +
	"WHERE request_id = ? AND status = 'active'"

// 结算第二步：分录 id 回填到 hold.settle_entry_id
const sqlHoldSettleEntry = "UPDATE holds SET settle_entry_id = ? WHERE request_id = ?"

// 释放：同上
const sqlHoldRelease = "UPDATE holds SET status = 'released', reason = ?, updated_at = FROM_UNIXTIME(?) WHERE request_id = ? AND status = 'active'"

// 标记冲正（只改状态，供账务归属与对账查询）
const sqlHoldReversed = "UPDATE holds SET status = 'reversed', updated_at = FROM_UNIXTIME(?) WHERE request_id = ? AND status = ?"

func holdFromRow(row map[string]any) *Hold {
	if row == nil {
		return nil
	}
	return &Hold{
		ID:          valInt(row, "id"),
		RequestID:   valStr(row, "request_id"),
		AccountID:   valInt(row, "account_id"),
		AmountU:     valInt(row, "amount_u"),
		EstimatedU:  valInt(row, "estimated_u"),
		ActualU:     valInt(row, "actual_u"),
		HasActual:   valInt(row, "has_actual") != 0,
		Status:      valStr(row, "status"),
		Reason:      valStr(row, "reason"),
		CreatedAt:   valInt(row, "created_at"),
		UpdatedAt:   valInt(row, "updated_at"),
		ExpiresAt:   valInt(row, "expires_at"),
		LeaseOwner:  valStr(row, "lease_owner"),
		LeaseUntil:  valInt(row, "lease_until"),
		SettleEntry: valInt(row, "settle_entry_id"),
	}
}

// SettlePolicy 结算策略：实际 > 预扣（估算偏小）时怎么处理。
type SettlePolicy struct {
	// Enforce 对应 billing_enforce 开关：true=余额不足直接拒付（结算返回
	// ErrInsufficientBalance，hold 保持 active 待重试/释放）；false=只记账不拦截，
	// 允许差额把可用余额扣成负数。
	Enforce bool
}

// PolicyFromEnforce 由 billing_enforce 开关构造策略（"1" 为开启）。
func PolicyFromEnforce(enforce bool) SettlePolicy {
	return SettlePolicy{Enforce: enforce}
}

// holdKey / settleKey / releaseKey / reversalKey 幂等键
func holdKey(reqID string) string    { return "hold:" + reqID }
func settleKey(reqID string) string  { return "settle:" + reqID }
func releaseKey(reqID string) string { return "release:" + reqID }
func reversalKey(id int64) string    { return "reversal:" + strconv.FormatInt(id, 10) }

// PreHoldResult 预扣结果
type PreHoldResult struct {
	Created bool   `json:"created"` // false=幂等重放（此前已预扣）
	Hold    *Hold  `json:"hold"`
	Entry   *Entry `json:"entry"`
}

// PreHold 预扣（冻结）amountU µ 元。
// 事务：1) 幂等预查 hold:<reqID>；2) 条件冻结 `UPDATE money_accounts SET frozen_u=frozen_u+?, available_u=available_u-?
// WHERE id=? AND available_u >= ?`，影响 0 行 → ErrInsufficientBalance（事务回滚，不留 hold/分录）；
// 3) INSERT holds(status=active, expires_at=now+1h)；4) INSERT ledger_entries(hold, amount=-amountU, frozen_delta=+amountU)。
// amountU == 0 时不改余额，仍写 hold + 0 分录（免费请求也要有账）。
func (s *Store) PreHold(reqID string, accountID, amountU int64) (*PreHoldResult, error) {
	if reqID == "" {
		return nil, fmt.Errorf("%w: request_id 为空", ErrInvalid)
	}
	if amountU < 0 || amountU > maxAmountU {
		return nil, fmt.Errorf("%w: 预扣金额非法 %d", ErrInvalid, amountU)
	}
	if s == nil || s.db == nil {
		return nil, errors.New("billingv2: store 未初始化")
	}
	res, err := s.preHoldOnce(reqID, accountID, amountU)
	if errors.Is(err, ErrDuplicateKey) {
		// 并发同 key：重放走「已存在」分支
		res, err = s.preHoldOnce(reqID, accountID, amountU)
	}
	if err != nil {
		return nil, err
	}
	return res, nil
}

// maxAmountU 金额上限（µ 元）：9e15 µ = 90 亿元，保证 int64 加减不溢出。
const maxAmountU int64 = 9_000_000_000_000_000

func (s *Store) preHoldOnce(reqID string, accountID, amountU int64) (*PreHoldResult, error) {
	var out *PreHoldResult
	err := s.db.Tx(func(tx Tx) error {
		if _, exists, err := s.ledgerExistsTx(tx, holdKey(reqID)); err != nil {
			return err
		} else if exists {
			h, err := s.holdByRequestTx(tx, reqID)
			if err != nil {
				return err
			}
			e, err := s.ledgerByKeyTx(tx, holdKey(reqID))
			if err != nil {
				return err
			}
			out = &PreHoldResult{Created: false, Hold: h, Entry: e}
			return nil
		}
		acc, err := s.accountLockTx(tx, accountID)
		if err != nil {
			return err
		}
		if amountU > 0 {
			if err := s.freezeTx(tx, accountID, amountU); err != nil {
				return err
			}
		}
		now := s.nowUnix()
		if _, _, err := tx.Exec(sqlHoldInsert, reqID, accountID, amountU, amountU, now, now,
			now+int64(defaultHoldTTL.Seconds())); err != nil {
			return err
		}
		e, _, err := s.insertEntryTx(tx, LedgerInput{
			AccountID:      accountID,
			EntryType:      EntryHold,
			AmountU:        -amountU,
			BalanceAfterU:  acc.AvailableU - amountU,
			FrozenDeltaU:   amountU,
			RequestID:      reqID,
			IdempotencyKey: holdKey(reqID),
			CreatedAt:      now,
		})
		if err != nil {
			return err
		}
		h, err := s.holdByRequestTx(tx, reqID)
		if err != nil {
			return err
		}
		out = &PreHoldResult{Created: true, Hold: h, Entry: e}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// SettleDetail 结算附加信息（落 ledger_entries.meta_json）
type SettleDetail struct {
	RequestLogID int64          `json:"request_log_id,omitempty"`
	Note         string         `json:"note,omitempty"`
	Fields       map[string]any `json:"fields,omitempty"`
}

// SettleResult 结算结果
type SettleResult struct {
	Created   bool   `json:"created"` // false=幂等重放
	Hold      *Hold  `json:"hold"`
	Settle    *Entry `json:"settle_entry"`
	Shortfall int64  `json:"shortfall_u"` // 实际 > 预扣时的差额（需补扣部分）
}

// Settle 结算：actualU µ 元为实际费用，幂等键 settle:<reqID>（重复调用返回 Created=false 与首次结果，不再改余额）。
// 三个分支（A = hold.amount_u）：actual == A → settle 分录 amount=0；actual < A → 退差额 A-actual 到可用；
// actual > A → shortfall = actual-A：Enforce=false 直接补扣（可用可负）；Enforce=true 且 available >= shortfall 补扣；
// Enforce=true 且 available < shortfall → ErrInsufficientBalance，hold 保持 active（可重试或 Release）。
// 非 active 的 hold 再 Settle → ErrConflict（已释放/已冲正不能收费）。详见 ADR 0006 §4。
func (s *Store) Settle(reqID string, actualU int64, detail SettleDetail, policy ...SettlePolicy) (*SettleResult, error) {
	if reqID == "" {
		return nil, fmt.Errorf("%w: request_id 为空", ErrInvalid)
	}
	if actualU < 0 {
		return nil, fmt.Errorf("%w: 实际费用为负 %d", ErrInvalid, actualU)
	}
	if s == nil || s.db == nil {
		return nil, errors.New("billingv2: store 未初始化")
	}
	pol := SettlePolicy{}
	if len(policy) > 0 {
		pol = policy[0]
	}
	res, err := s.settleOnce(reqID, actualU, detail, pol)
	if errors.Is(err, ErrDuplicateKey) || errors.Is(err, ErrConflict) || snapshotConflict(err) {
		return s.settleOnce(reqID, actualU, detail, pol)
	}
	return res, err
}

func (s *Store) settleOnce(reqID string, actualU int64, detail SettleDetail, policy SettlePolicy) (*SettleResult, error) {
	var out *SettleResult
	err := s.db.Tx(func(tx Tx) error {
		// 幂等预查：已结算过直接返回首次结果
		if _, exists, err := s.ledgerExistsTx(tx, settleKey(reqID)); err != nil {
			return err
		} else if exists {
			h, err := s.holdByRequestTx(tx, reqID)
			if err != nil {
				return err
			}
			e, err := s.ledgerByKeyTx(tx, settleKey(reqID))
			if err != nil {
				return err
			}
			out = &SettleResult{Created: false, Hold: h, Settle: e, Shortfall: shortfallOf(h.AmountU, actualU)}
			return nil
		}
		h, err := s.holdByRequestTx(tx, reqID)
		if err != nil {
			return err
		}
		if h.Status != HoldActive {
			return fmt.Errorf("%w: hold %s 状态为 %s，不能结算", ErrConflict, reqID, h.Status)
		}
		// 账户存在性确认（不存在直接 ErrNotFound；后面条件 UPDATE 也会兜底）
		if _, err := s.accountLockTx(tx, h.AccountID); err != nil {
			return err
		}
		now := s.nowUnix()
		shortfall := shortfallOf(h.AmountU, actualU)
		// 先处理补扣：实际 > 预扣时把差额并入冻结（Enforce 下要求可用够，
		// 否则 freezTx 返回 ErrInsufficientBalance，hold 保持 active）
		if shortfall > 0 {
			if policy.Enforce {
				if err := s.freezeTx(tx, h.AccountID, shortfall); err != nil {
					return err
				}
			} else if err := s.freezeAllowNegativeTx(tx, h.AccountID, shortfall); err != nil {
				return err
			}
		}
		// 把「预扣 + 补扣」的冻结全部解冻，同时扣掉实际费用（单条原子 UPDATE）
		holdTotal := h.AmountU + shortfall
		if err := s.unfreezeAndDebitTx(tx, h.AccountID, holdTotal, actualU); err != nil {
			return err
		}
		// settle 分录：金额 = -(actual - A)（差额退/补），frozen 变化 = -A；
		// 补扣时额外的 +shortfall 冻结与 -shortfall 扣减相抵，不体现在分录。
		amount := -(actualU - h.AmountU)
		frozenDelta := -h.AmountU
		accAfter, err := s.accountLockTx(tx, h.AccountID)
		if err != nil {
			return err
		}
		// 先推进 hold 状态（条件更新 AND status='active'，行锁串行化同 reqID
		// 的并发结算）：影响 0 行说明已被别的路径推进 → ErrConflict，事务回滚
		// （此时还没写分录，不留孤儿）。
		affected, _, err := tx.Exec(sqlHoldSettle, actualU, now, reqID)
		if err != nil {
			return err
		}
		if affected == 0 {
			return fmt.Errorf("%w: hold %s 状态已变化", ErrConflict, reqID)
		}
		e, _, err := s.insertEntryTx(tx, LedgerInput{
			AccountID:      h.AccountID,
			EntryType:      EntrySettle,
			AmountU:        amount,
			BalanceAfterU:  accAfter.AvailableU,
			FrozenDeltaU:   frozenDelta,
			RequestID:      reqID,
			RequestLogID:   detail.RequestLogID,
			IdempotencyKey: settleKey(reqID),
			MetaJSON:       marshalSettleMeta(detail),
			CreatedAt:      now,
		})
		if err != nil {
			return err
		}
		if _, _, err := tx.Exec(sqlHoldSettleEntry, e.ID, reqID); err != nil {
			return err
		}
		h2, err := s.holdByRequestTx(tx, reqID)
		if err != nil {
			return err
		}
		out = &SettleResult{Created: true, Hold: h2, Settle: e, Shortfall: shortfall}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// shortfallOf 实际 > 预扣时的差额（否则 0）
func shortfallOf(holdAmountU, actualU int64) int64 {
	if actualU > holdAmountU {
		return actualU - holdAmountU
	}
	return 0
}

// marshalSettleMeta 组装 meta_json：note + 透传 fields
func marshalSettleMeta(d SettleDetail) string {
	m := map[string]any{}
	if d.Note != "" {
		m["note"] = d.Note
	}
	if len(d.Fields) > 0 {
		m["fields"] = d.Fields
	}
	if len(m) == 0 {
		return ""
	}
	b, err := json.Marshal(m)
	if err != nil {
		return ""
	}
	return string(b)
}

// freezeAllowNegativeTx 允许透支的补充冻结（Enforce=false 分支）：
// frozen += amount, available -= amount（不要求 available >= amount）。
func (s *Store) freezeAllowNegativeTx(tx Tx, accountID, amountU int64) error {
	affected, _, err := tx.Exec(
		"UPDATE money_accounts SET frozen_u = frozen_u + ?, available_u = available_u - ?, version = version + 1, updated_at = FROM_UNIXTIME(?) WHERE id = ?",
		amountU, amountU, s.nowUnix(), accountID)
	if err != nil {
		return err
	}
	if affected == 0 {
		return ErrNotFound
	}
	return nil
}

// ReleaseResult 释放结果
type ReleaseResult struct {
	Created bool   `json:"created"` // false=幂等重放
	Hold    *Hold  `json:"hold"`
	Entry   *Entry `json:"entry"`
}

// Release 释放预扣（上游失败/客户端断开/超时且无输出）：全额解冻。
//
// 幂等键 release:<reqID>；已 released 再调用返回 Created=false（当成功）；
// 已 settled / reversed 再 Release → ErrConflict（已结算不应释放）。
func (s *Store) Release(reqID, reason string) (*ReleaseResult, error) {
	if reqID == "" {
		return nil, fmt.Errorf("%w: request_id 为空", ErrInvalid)
	}
	if s == nil || s.db == nil {
		return nil, errors.New("billingv2: store 未初始化")
	}
	res, err := s.releaseOnce(reqID, reason)
	if errors.Is(err, ErrDuplicateKey) {
		res, err = s.releaseOnce(reqID, reason)
	}
	if err != nil {
		return nil, err
	}
	return res, nil
}

func (s *Store) releaseOnce(reqID, reason string) (*ReleaseResult, error) {
	var out *ReleaseResult
	err := s.db.Tx(func(tx Tx) error {
		if _, exists, err := s.ledgerExistsTx(tx, releaseKey(reqID)); err != nil {
			return err
		} else if exists {
			h, err := s.holdByRequestTx(tx, reqID)
			if err != nil {
				return err
			}
			e, err := s.ledgerByKeyTx(tx, releaseKey(reqID))
			if err != nil {
				return err
			}
			out = &ReleaseResult{Created: false, Hold: h, Entry: e}
			return nil
		}
		h, err := s.holdByRequestTx(tx, reqID)
		if err != nil {
			return err
		}
		if h.Status != HoldActive {
			return fmt.Errorf("%w: hold %s 状态为 %s，不能释放", ErrConflict, reqID, h.Status)
		}
		acc, err := s.accountLockTx(tx, h.AccountID)
		if err != nil {
			return err
		}
		now := s.nowUnix()
		if h.AmountU > 0 {
			if err := s.unfreezeTx(tx, h.AccountID, h.AmountU); err != nil {
				return err
			}
		}
		affected, _, err := tx.Exec(sqlHoldRelease, reason, now, reqID)
		if err != nil {
			return err
		}
		if affected == 0 {
			return fmt.Errorf("%w: hold %s 状态已变化", ErrConflict, reqID)
		}
		e, _, err := s.insertEntryTx(tx, LedgerInput{
			AccountID:      h.AccountID,
			EntryType:      EntryHoldRelease,
			AmountU:        h.AmountU,
			BalanceAfterU:  acc.AvailableU + h.AmountU,
			FrozenDeltaU:   -h.AmountU,
			RequestID:      reqID,
			IdempotencyKey: releaseKey(reqID),
			MetaJSON:       reasonMeta(reason),
			CreatedAt:      now,
		})
		if err != nil {
			return err
		}
		h2, err := s.holdByRequestTx(tx, reqID)
		if err != nil {
			return err
		}
		out = &ReleaseResult{Created: true, Hold: h2, Entry: e}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

func reasonMeta(reason string) string {
	if reason == "" {
		return ""
	}
	b, _ := json.Marshal(map[string]any{"reason": reason})
	return string(b)
}

// ReverseResult 冲正结果
type ReverseResult struct {
	Created  bool   `json:"created"` // false=幂等重放（该分录已被冲正）
	Reversal *Entry `json:"reversal"`
	Hold     *Hold  `json:"hold,omitempty"`
}

// Reverse 冲正一笔分录：写反向分录（不改原分录），幂等键 reversal:<entryID>；同一分录只能冲正一次。
// 冲正 hold（原 amount=-A、frozen_delta=+A）→ reverse amount=+A、frozen_delta=-A（可用加回 A、冻结减回 A），
// 冲正结算退回实际消费额。冲正预扣仅允许 active 状态，防止挪用其他预扣的冻结额。
func (s *Store) Reverse(entryID int64, reason, operator string) (*ReverseResult, error) {
	if entryID <= 0 {
		return nil, fmt.Errorf("%w: entry_id 非法 %d", ErrInvalid, entryID)
	}
	if s == nil || s.db == nil {
		return nil, errors.New("billingv2: store 未初始化")
	}
	res, err := s.reverseOnce(entryID, reason, operator)
	if errors.Is(err, ErrDuplicateKey) {
		res, err = s.reverseOnce(entryID, reason, operator)
	}
	if err != nil {
		return nil, err
	}
	return res, nil
}

func (s *Store) reverseOnce(entryID int64, reason, operator string) (*ReverseResult, error) {
	var out *ReverseResult
	err := s.db.Tx(func(tx Tx) error {
		orig, err := s.entryByIDTx(tx, entryID)
		if err != nil {
			return err
		}
		if _, exists, err := s.ledgerExistsTx(tx, reversalKey(entryID)); err != nil {
			return err
		} else if exists {
			e, err := s.ledgerByKeyTx(tx, reversalKey(entryID))
			if err != nil {
				return err
			}
			out = &ReverseResult{Created: false, Reversal: e}
			return nil
		}
		if orig.EntryType == EntryReversal {
			return fmt.Errorf("%w: 不能冲正一笔冲正分录", ErrConflict)
		}
		if orig.EntryType == EntryHoldRelease {
			return ErrConflict
		}
		var h *Hold
		if orig.EntryType == EntryHold || orig.EntryType == EntrySettle {
			status := HoldActive
			if orig.EntryType == EntrySettle {
				status = HoldSettled
			}
			affected, _, err := tx.Exec(sqlHoldReversed, s.nowUnix(), orig.RequestID, status)
			if err != nil {
				return err
			}
			if affected != 1 {
				return ErrConflict
			}
			h, err = s.holdByRequestTx(tx, orig.RequestID)
			if err != nil {
				return err
			}
			if h.AccountID != orig.AccountID {
				return ErrConflict
			}
		}
		if _, err := s.accountLockTx(tx, orig.AccountID); err != nil {
			return err
		}
		now := s.nowUnix()
		revAmount := -orig.AmountU
		if orig.EntryType == EntrySettle {
			revAmount -= orig.FrozenDeltaU
		}
		revFrozen := int64(0)
		availDelta := revAmount
		if orig.EntryType == EntryHold {
			// 冲正 hold = 释放：可用加回 A，冻结减回 A
			revFrozen = -orig.FrozenDeltaU
			availDelta = -orig.AmountU // = A
		}
		if availDelta != 0 || revFrozen != 0 {
			affected, _, err := tx.Exec(
				"UPDATE money_accounts SET available_u = available_u + ?, frozen_u = frozen_u + ?, version = version + 1, updated_at = FROM_UNIXTIME(?) WHERE id = ? AND frozen_u + ? >= 0",
				availDelta, revFrozen, now, orig.AccountID, revFrozen)
			if err != nil {
				return err
			}
			if affected == 0 {
				return fmt.Errorf("%w: 账户 %d 冲正失败（冻结不足）", ErrConflict, orig.AccountID)
			}
		}
		accAfter, err := s.accountLockTx(tx, orig.AccountID)
		if err != nil {
			return err
		}
		e, _, err := s.insertEntryTx(tx, LedgerInput{
			AccountID:      orig.AccountID,
			EntryType:      EntryReversal,
			AmountU:        revAmount,
			BalanceAfterU:  accAfter.AvailableU,
			FrozenDeltaU:   revFrozen,
			RequestID:      orig.RequestID,
			RequestLogID:   orig.RequestLogID,
			IdempotencyKey: reversalKey(entryID),
			RefEntryID:     entryID,
			MetaJSON:       reasonMeta(reason),
			Operator:       operator,
			CreatedAt:      now,
		})
		if err != nil {
			return err
		}
		out = &ReverseResult{Created: true, Reversal: e, Hold: h}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

func (s *Store) entryByIDTx(tx Tx, id int64) (*Entry, error) {
	row, err := tx.QueryRow(sqlLedgerByID, id)
	if err != nil {
		if fuzzyNoRows(err) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	return entryFromRow(row), nil
}

func (s *Store) holdByRequestTx(tx Tx, reqID string) (*Hold, error) {
	row, err := tx.QueryRow(sqlHoldByRequest, reqID)
	if err != nil {
		if fuzzyNoRows(err) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	return holdFromRow(row), nil
}

// GetHold 查预扣单（不存在 ErrNotFound）。
func (s *Store) GetHold(reqID string) (*Hold, error) {
	if s == nil || s.db == nil {
		return nil, errors.New("billingv2: store 未初始化")
	}
	rows, err := s.db.Query(sqlHoldByRequest, reqID)
	if err != nil {
		return nil, err
	}
	if len(rows) == 0 {
		return nil, ErrNotFound
	}
	return holdFromRow(rows[0]), nil
}
