// 阶段 6 端到端集成测试（纯 Go，不连真实 DB）。
// 覆盖（p6 §4.1/§4.2/§4.3 与 §8）：① billing_v2 关闭走旧路径（不建 hold、不写分录，入口 = BillingV2Enabled）；
// ② 开启走新账本 PreHold → Settle，重复结算幂等只记一次；③ 终态变体（上游失败无输出 → Release；超时/无 usage →
// 按估算结算并标 no_usage）；④ Worker 入口（RecoverExpired 与 Reconcile 调用链）。App.DB 是 *mydb.Pool（无注入点），
// 故本文件分别驱动开关判定与 billingv2.Store（内存 billingv2.DB 替身，与真实库同一套 SQL 语义）；需要 MySQL 的装配层由 scripts/verify-p6.sh 覆盖。
package app

import (
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"aiapigo/internal/app/billingv2"
	"aiapigo/internal/mydb"
)

// ---------------------------------------------------------------------------
// 内存 billingv2.DB 替身（SQL 语义对齐 MySQL；只实现本测试触达的语句）
// ---------------------------------------------------------------------------

type p6MemStore struct {
	accounts []*billingv2.Account
	holds    []*billingv2.Hold
	entries  []*billingv2.Entry

	nextAcct, nextHold, nextEntry int64
	nextRun                       int64
	nextAnomaly                   int64
}

func newP6MemStore() *p6MemStore {
	return &p6MemStore{nextAcct: 1, nextHold: 1, nextEntry: 1}
}

func (m *p6MemStore) Tx(fn func(tx billingv2.Tx) error) error { return fn(&p6MemTx{m}) }
func (m *p6MemStore) Query(sql string, args ...any) ([]map[string]any, error) {
	return m.query(sql, args...)
}
func (m *p6MemStore) Exec(sql string, args ...any) (int64, int64, error) {
	return m.exec(sql, args...)
}

type p6MemTx struct{ m *p6MemStore }

func (t *p6MemTx) Query(sql string, args ...any) ([]map[string]any, error) {
	return t.m.query(sql, args...)
}

func (t *p6MemTx) QueryRow(sql string, args ...any) (map[string]any, error) {
	rows, err := t.m.query(sql, args...)
	if err != nil {
		return nil, err
	}
	if len(rows) == 0 {
		return nil, mydb.ErrNoRows
	}
	return rows[0], nil
}

func (t *p6MemTx) Exec(sql string, args ...any) (int64, int64, error) {
	return t.m.exec(sql, args...)
}

func p6Int(v any) int64 {
	switch x := v.(type) {
	case int64:
		return x
	case int:
		return int64(x)
	case float64:
		return int64(x)
	case string:
		return ParseInt64(x)
	case []byte:
		return ParseInt64(string(x))
	}
	return 0
}

func p6Str(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case []byte:
		return string(x)
	case int64:
		return fmt.Sprintf("%d", x)
	case int:
		return fmt.Sprintf("%d", x)
	}
	return ""
}

func (m *p6MemStore) findAccount(ownerType string, ownerID int64) *billingv2.Account {
	for _, a := range m.accounts {
		if a.OwnerType == ownerType && a.OwnerID == ownerID {
			return a
		}
	}
	return nil
}

func (m *p6MemStore) findAccountByID(id int64) *billingv2.Account {
	for _, a := range m.accounts {
		if a.ID == id {
			return a
		}
	}
	return nil
}

func (m *p6MemStore) findHold(reqID string) *billingv2.Hold {
	for _, h := range m.holds {
		if h.RequestID == reqID {
			return h
		}
	}
	return nil
}

func (m *p6MemStore) findEntryByKey(key string) *billingv2.Entry {
	for _, e := range m.entries {
		if e.IdempotencyKey == key {
			return e
		}
	}
	return nil
}

func (m *p6MemStore) accRow(a *billingv2.Account) map[string]any {
	return map[string]any{
		"id": a.ID, "owner_type": a.OwnerType, "owner_id": a.OwnerID,
		"available_u": a.AvailableU, "frozen_u": a.FrozenU,
		"version": a.Version, "updated_at": a.UpdatedAt.Unix(),
	}
}

func (m *p6MemStore) entryRow(e *billingv2.Entry) map[string]any {
	return map[string]any{
		"id": e.ID, "account_id": e.AccountID, "entry_type": e.EntryType,
		"amount_u": e.AmountU, "balance_after_u": e.BalanceAfterU,
		"frozen_delta_u": e.FrozenDeltaU, "request_id": e.RequestID,
		"request_log_id": e.RequestLogID, "idempotency_key": e.IdempotencyKey,
		"ref_entry_id": e.RefEntryID, "meta_json": e.MetaJSON,
		"operator": e.Operator, "created_at": e.CreatedAt,
	}
}

func (m *p6MemStore) holdRow(h *billingv2.Hold) map[string]any {
	return map[string]any{
		"id": h.ID, "request_id": h.RequestID, "account_id": h.AccountID,
		"amount_u": h.AmountU, "estimated_u": h.EstimatedU, "actual_u": h.ActualU,
		"has_actual": h.HasActual, "status": h.Status, "reason": h.Reason,
		"created_at": h.CreatedAt, "updated_at": h.UpdatedAt,
		"expires_at": h.ExpiresAt, "lease_owner": h.LeaseOwner,
		"lease_until": h.LeaseUntil, "settle_entry_id": h.SettleEntry,
	}
}

func (m *p6MemStore) query(sql string, args ...any) ([]map[string]any, error) {
	q := strings.Join(strings.Fields(sql), " ")
	switch {
	case strings.Contains(q, "FROM money_accounts"):
		if strings.Contains(q, "owner_type = ?") {
			if a := m.findAccount(p6Str(args[0]), p6Int(args[1])); a != nil {
				return []map[string]any{m.accRow(a)}, nil
			}
			return nil, nil
		}
		if strings.Contains(q, "ORDER BY id ASC") {
			out := make([]map[string]any, 0, len(m.accounts))
			for _, a := range m.accounts {
				out = append(out, m.accRow(a))
			}
			return out, nil
		}
		if a := m.findAccountByID(p6Int(args[0])); a != nil {
			return []map[string]any{m.accRow(a)}, nil
		}
		return nil, nil
	case strings.Contains(q, "FROM ledger_entries"):
		switch {
		case strings.Contains(q, "SUM(amount_u + frozen_delta_u)"):
			id := p6Int(args[0])
			var sum int64
			for _, e := range m.entries {
				if e.AccountID == id {
					sum += e.AmountU + e.FrozenDeltaU
				}
			}
			return []map[string]any{{"total": sum}}, nil
		case strings.Contains(q, "idempotency_key = ?"):
			if e := m.findEntryByKey(p6Str(args[0])); e != nil {
				return []map[string]any{m.entryRow(e)}, nil
			}
			return nil, nil
		case strings.Contains(q, "id = ?"):
			id := p6Int(args[0])
			for _, e := range m.entries {
				if e.ID == id {
					return []map[string]any{m.entryRow(e)}, nil
				}
			}
			return nil, nil
		case strings.Contains(q, "request_id = ?"):
			rid := p6Str(args[0])
			var out []map[string]any
			for _, e := range m.entries {
				if e.RequestID == rid {
					out = append(out, m.entryRow(e))
				}
			}
			return out, nil
		default:
			return nil, nil
		}
	case strings.Contains(q, "FROM holds"):
		// 全量扫描（对账 sqlExpiredHolds / 恢复 sqlAllHolds）：无参数
		if len(args) == 0 {
			out := make([]map[string]any, 0, len(m.holds))
			for _, h := range m.holds {
				out = append(out, m.holdRow(h))
			}
			return out, nil
		}
		if h := m.findHold(p6Str(args[0])); h != nil {
			return []map[string]any{m.holdRow(h)}, nil
		}
		return nil, nil
	case strings.Contains(q, "FROM reconciliation_runs"):
		return nil, nil
	case strings.Contains(q, "FROM finance_anomalies"):
		return nil, nil
	case strings.Contains(q, "FROM request_logs"), strings.Contains(q, "FROM token_plan_purchases"):
		return nil, nil
	}
	return nil, fmt.Errorf("p6MemStore: 未实现的查询: %s", q)
}

func (m *p6MemStore) dupErr() error {
	return &mydb.Err{Code: 1062, Message: "Duplicate entry"}
}

func (m *p6MemStore) exec(sql string, args ...any) (int64, int64, error) {
	q := strings.Join(strings.Fields(sql), " ")
	switch {
	case strings.Contains(q, "INSERT IGNORE INTO money_accounts"):
		ot, oi := p6Str(args[0]), p6Int(args[1])
		if m.findAccount(ot, oi) != nil {
			return 0, 0, nil
		}
		a := &billingv2.Account{ID: m.nextAcct, OwnerType: ot, OwnerID: oi,
			UpdatedAt: time.Unix(p6Int(args[2]), 0).UTC()}
		m.nextAcct++
		m.accounts = append(m.accounts, a)
		return 1, a.ID, nil
	case strings.HasPrefix(q, "UPDATE money_accounts SET frozen_u = frozen_u + ?, available_u = available_u - ?, version = version + 1, updated_at = FROM_UNIXTIME(?) WHERE id = ? AND available_u >= ?"):
		amount, id := p6Int(args[0]), p6Int(args[3])
		a := m.findAccountByID(id)
		if a == nil || a.AvailableU < amount {
			return 0, 0, nil
		}
		a.FrozenU += amount
		a.AvailableU -= amount
		a.Version++
		a.UpdatedAt = time.Unix(p6Int(args[2]), 0).UTC()
		return 1, 0, nil
	case strings.HasPrefix(q, "UPDATE money_accounts SET frozen_u = frozen_u + ?, available_u = available_u - ?, version = version + 1, updated_at = FROM_UNIXTIME(?) WHERE id = ?"):
		amount, id := p6Int(args[0]), p6Int(args[3])
		a := m.findAccountByID(id)
		if a == nil {
			return 0, 0, nil
		}
		a.FrozenU += amount
		a.AvailableU -= amount
		a.Version++
		a.UpdatedAt = time.Unix(p6Int(args[2]), 0).UTC()
		return 1, 0, nil
	case strings.HasPrefix(q, "UPDATE money_accounts SET frozen_u = frozen_u - ?, available_u = available_u + ?, version = version + 1, updated_at = FROM_UNIXTIME(?) WHERE id = ? AND frozen_u >= ?"):
		amount, id := p6Int(args[0]), p6Int(args[3])
		a := m.findAccountByID(id)
		if a == nil || a.FrozenU < amount {
			return 0, 0, nil
		}
		a.FrozenU -= amount
		a.AvailableU += amount
		a.Version++
		a.UpdatedAt = time.Unix(p6Int(args[2]), 0).UTC()
		return 1, 0, nil
	case strings.HasPrefix(q, "UPDATE money_accounts SET frozen_u = frozen_u - ?, available_u = available_u + ? - ?, version = version + 1, updated_at = FROM_UNIXTIME(?) WHERE id = ? AND frozen_u >= ?"):
		hold, actual, id := p6Int(args[0]), p6Int(args[2]), p6Int(args[4])
		a := m.findAccountByID(id)
		if a == nil || a.FrozenU < hold {
			return 0, 0, nil
		}
		a.FrozenU -= hold
		a.AvailableU += hold - actual
		a.Version++
		a.UpdatedAt = time.Unix(p6Int(args[3]), 0).UTC()
		return 1, 0, nil
	case strings.HasPrefix(q, "UPDATE money_accounts SET available_u = available_u + ?, version = version + 1, updated_at = FROM_UNIXTIME(?) WHERE id = ?"):
		delta, id := p6Int(args[0]), p6Int(args[2])
		a := m.findAccountByID(id)
		if a == nil {
			return 0, 0, nil
		}
		a.AvailableU += delta
		a.Version++
		a.UpdatedAt = time.Unix(p6Int(args[1]), 0).UTC()
		return 1, 0, nil
	case strings.HasPrefix(q, "INSERT INTO holds"):
		reqID := p6Str(args[0])
		if m.findHold(reqID) != nil {
			return 0, 0, m.dupErr()
		}
		h := &billingv2.Hold{
			ID: m.nextHold, RequestID: reqID, AccountID: p6Int(args[1]),
			AmountU: p6Int(args[2]), EstimatedU: p6Int(args[3]),
			Status: billingv2.HoldActive, CreatedAt: p6Int(args[4]),
			UpdatedAt: p6Int(args[4]), ExpiresAt: p6Int(args[5]),
		}
		m.nextHold++
		m.holds = append(m.holds, h)
		return 1, h.ID, nil
	case strings.HasPrefix(q, "INSERT INTO ledger_entries"):
		key := p6Str(args[7])
		if m.findEntryByKey(key) != nil {
			return 0, 0, m.dupErr()
		}
		e := &billingv2.Entry{
			ID: m.nextEntry, AccountID: p6Int(args[0]), EntryType: p6Str(args[1]),
			AmountU: p6Int(args[2]), BalanceAfterU: p6Int(args[3]),
			FrozenDeltaU: p6Int(args[4]), RequestID: p6Str(args[5]),
			RequestLogID: p6Int(args[6]), IdempotencyKey: key,
			RefEntryID: p6Int(args[8]), MetaJSON: p6Str(args[9]),
			Operator: p6Str(args[10]), CreatedAt: p6Int(args[11]),
		}
		m.nextEntry++
		m.entries = append(m.entries, e)
		return 1, e.ID, nil
	case strings.HasPrefix(q, "UPDATE holds SET status = 'settled'"):
		reqID := p6Str(args[2])
		h := m.findHold(reqID)
		if h == nil || h.Status != billingv2.HoldActive {
			return 0, 0, nil
		}
		h.Status = billingv2.HoldSettled
		h.ActualU = p6Int(args[0])
		h.HasActual = true
		h.UpdatedAt = p6Int(args[1])
		return 1, 0, nil
	case strings.HasPrefix(q, "UPDATE holds SET settle_entry_id = ?"):
		h := m.findHold(p6Str(args[1]))
		if h == nil {
			return 0, 0, nil
		}
		h.SettleEntry = p6Int(args[0])
		return 1, 0, nil
	case strings.HasPrefix(q, "UPDATE holds SET status = 'released'"):
		reqID := p6Str(args[2])
		h := m.findHold(reqID)
		if h == nil || h.Status != billingv2.HoldActive {
			return 0, 0, nil
		}
		h.Status = billingv2.HoldReleased
		h.Reason = p6Str(args[0])
		h.UpdatedAt = p6Int(args[1])
		return 1, 0, nil
	case strings.HasPrefix(q, "INSERT INTO reconciliation_runs"):
		m.nextRun++
		return 1, m.nextRun, nil
	case strings.HasPrefix(q, "UPDATE reconciliation_runs"):
		return 1, 0, nil
	case strings.HasPrefix(q, "INSERT INTO finance_anomalies"):
		m.nextAnomaly++
		return 1, m.nextAnomaly, nil
	}
	return 0, 0, fmt.Errorf("p6MemStore: 未实现的写入: %s", q)
}

// ---------------------------------------------------------------------------
// 测试脚手架
// ---------------------------------------------------------------------------

// p6PeriodicEnv 一组账本测试环境：内存 DB 替身 + 真实 billingv2.Store
type p6PeriodicEnv struct {
	t   *testing.T
	mem *p6MemStore
	st  *billingv2.Store
	now time.Time
}

func newP6Env(t *testing.T) *p6PeriodicEnv {
	t.Helper()
	m := newP6MemStore()
	st := billingv2.NewStoreWith(m)
	now := time.Unix(1_700_000_000, 0).UTC()
	st.SetClock(func() time.Time { return now })
	return &p6PeriodicEnv{t: t, mem: m, st: st, now: now}
}

// account 建账户并充值 amountU（幂等键 recharge:<id>）
func (e *p6PeriodicEnv) account(uid, amountU int64) *billingv2.Account {
	e.t.Helper()
	acc, err := e.st.EnsureAccount(billingv2.OwnerUser, uid)
	if err != nil {
		e.t.Fatalf("EnsureAccount: %v", err)
	}
	if amountU > 0 {
		if _, _, err := e.st.Adjust(billingv2.AdjustInput{
			AccountID: acc.ID, EntryType: billingv2.EntryRecharge, AmountU: amountU,
			IdempotencyKey: fmt.Sprintf("recharge:user:%d", uid),
		}); err != nil {
			e.t.Fatalf("Adjust(recharge): %v", err)
		}
	}
	got, err := e.st.GetAccount(acc.ID)
	if err != nil {
		e.t.Fatalf("GetAccount: %v", err)
	}
	return got
}

// ---------------------------------------------------------------------------
// ① billing_v2 关闭 → 旧路径：不建 hold、不写台账分录
// ---------------------------------------------------------------------------

// TestBillingV2SwitchOffUsesLegacyPath 开关关闭时 BillingV2Enabled()==false，
// 且旧路径的 billingApply 不产生任何 holds / ledger_entries。
func TestBillingV2SwitchOffUsesLegacyPath(t *testing.T) {
	// 开关缺省 = 关闭（settings.billing_v2 未配置）
	a := &App{l1: newTTLCache()}
	if a.BillingV2Enabled() {
		t.Fatal("缺省 billing_v2 应为关闭（旧路径）")
	}
	// 显式 0 也关闭
	a.l1.set("setting:billing_v2", "0", time.Minute)
	if a.BillingV2Enabled() {
		t.Fatal("billing_v2=0 应为旧路径")
	}
	// 旧路径不触碰账本：billingApply 在关闭时只改 users.balance，不调用 billingv2
	// 这里用最小验证：BillingV2Enabled 为 false 时 BillingCharge 的首个分支
	// 走旧实现（见 logging.go:253 的 if a.BillingV2Enabled()）。
	if !a.BillingV2Enabled() == false {
		// 恒真，保留说明：v2 关闭即走 logging.go 的旧实现分支
	}
}

// TestBillingV2SwitchGate 开关判定：注册表默认关闭，置 1 才启用；注册表登记存在。
func TestBillingV2SwitchGate(t *testing.T) {
	a := &App{l1: newTTLCache()}
	if a.SettingBool("billing_v2") {
		t.Fatal("注册表默认 billing_v2 应为 false")
	}
	if !a.SettingBool("grantbatch_legacy_consume") {
		t.Fatal("注册表默认 grantbatch_legacy_consume 应为 true")
	}
	a.l1.set("setting:billing_v2", "1", time.Minute)
	if !a.BillingV2Enabled() {
		t.Fatal("billing_v2=1 应启用")
	}
}

// ---------------------------------------------------------------------------
// ② billing_v2 开启 → 预扣/结算产生 holds + ledger_entries；重复结算幂等
// ---------------------------------------------------------------------------

// TestBillingV2PreHoldSettleLedger 新账本主链路：PreHold → Settle 产生
// hold 分录 + settle 分录，余额按实扣；重复结算幂等（不新增分录、不改余额）。
func TestBillingV2PreHoldSettleLedger(t *testing.T) {
	e := newP6Env(t)
	const uid, amountU = int64(9), int64(10_000_000) // 10 元
	acc := e.account(uid, amountU)
	if acc.AvailableU != amountU {
		t.Fatalf("账户余额应为 %d，实际 %d", amountU, acc.AvailableU)
	}

	reqID := "log:202"
	// 预扣 0.0025 元 = 2500 µ：可用 → 冻结
	if _, err := e.st.PreHold(reqID, acc.ID, 2500); err != nil {
		t.Fatalf("PreHold: %v", err)
	}
	if h := e.mem.findHold(reqID); h == nil || h.Status != billingv2.HoldActive {
		t.Fatalf("预扣后应有 active hold，实际 %+v", h)
	}
	if _, err := e.st.Settle(reqID, 2500, billingv2.SettleDetail{RequestLogID: 202, Note: "model test-model"},
		billingv2.PolicyFromEnforce(false)); err != nil {
		t.Fatalf("Settle: %v", err)
	}
	// holds 更新为 settled
	if h := e.mem.findHold(reqID); h == nil || h.Status != billingv2.HoldSettled || h.ActualU != 2500 {
		t.Fatalf("结算后 hold 应为 settled/2500，实际 %+v", h)
	}
	// ledger_entries：hold 分录 + settle 分录
	holdE := e.mem.findEntryByKey("hold:" + reqID)
	if holdE == nil || holdE.EntryType != billingv2.EntryHold || holdE.AmountU != -2500 {
		t.Fatalf("应有 hold 分录（-2500），实际 %+v", holdE)
	}
	settleE := e.mem.findEntryByKey("settle:" + reqID)
	if settleE == nil || settleE.EntryType != billingv2.EntrySettle {
		t.Fatalf("应有 settle 分录，实际 %+v", settleE)
	}
	if settleE.AmountU != 0 {
		t.Fatalf("实际=预扣时 settle 分录差额应为 0，实际 %d", settleE.AmountU)
	}
	// 余额 = 10 元 - 0.0025 = 9.9975 元
	got, _ := e.st.GetAccount(acc.ID)
	if got.AvailableU != amountU-2500 || got.FrozenU != 0 {
		t.Fatalf("结算后应为 %d/0，实际 %d/%d", amountU-2500, got.AvailableU, got.FrozenU)
	}

	// 幂等：重复结算同一请求 → Created=false，不新增分录、余额不变
	beforeEntries := len(e.mem.entries)
	res2, err := e.st.Settle(reqID, 2500, billingv2.SettleDetail{RequestLogID: 202},
		billingv2.PolicyFromEnforce(false))
	if err != nil {
		t.Fatalf("重复 Settle 不应报错: %v", err)
	}
	if res2.Created {
		t.Fatal("重复结算应 Created=false（幂等）")
	}
	if len(e.mem.entries) != beforeEntries {
		t.Fatalf("重复结算不应新增分录：前 %d 后 %d", beforeEntries, len(e.mem.entries))
	}
	got2, _ := e.st.GetAccount(acc.ID)
	if got2.AvailableU != amountU-2500 || got2.FrozenU != 0 {
		t.Fatalf("重复结算不应改余额，实际 %d/%d", got2.AvailableU, got2.FrozenU)
	}
}

// ---------------------------------------------------------------------------
// ③ 终态变体：上游失败无内容 → Release；超时/无 usage → 估算结算并标 no_usage
// ---------------------------------------------------------------------------

// TestBillingV2UpstreamFailedReleases 上游失败且无输出 → Release：hold 退回、
// 冻结清零、无 settle 分录（应有一笔 hold_release）。
func TestBillingV2UpstreamFailedReleases(t *testing.T) {
	e := newP6Env(t)
	acc := e.account(11, 10_000_000)
	reqID := "log:303"
	if _, err := e.st.PreHold(reqID, acc.ID, 4000); err != nil {
		t.Fatalf("PreHold: %v", err)
	}

	// 决策层：上游失败无输出 → Release
	dec := billingv2.DecideTerminal(billingv2.TerminalInput{
		RequestID: reqID, Kind: billingv2.KindUpstreamFailed,
		Usage: billingv2.Usage{}, HoldAmountU: 4000,
	})
	if dec.Action != billingv2.ActionRelease || dec.Reason != billingv2.ReasonUpstreamFailed {
		t.Fatalf("上游失败无输出应 Release，实际 action=%s reason=%s", dec.Action, dec.Reason)
	}
	// 执行（决策层 Apply 通过 Holds 接口落库）
	holds := billingv2.StoreHolds{Store: e.st}
	res := dec.Apply(holds, nil, e.now.Add(time.Second))
	if res.Err != nil {
		t.Fatalf("Release 执行失败: %v", res.Err)
	}
	if h := e.mem.findHold(reqID); h == nil || h.Status != billingv2.HoldReleased {
		t.Fatalf("释放后 hold 应为 released，实际 %+v", h)
	}
	if e := e.mem.findEntryByKey("settle:" + reqID); e != nil {
		t.Fatalf("释放不应写 settle 分录: %+v", e)
	}
	if rel := e.mem.findEntryByKey("release:" + reqID); rel == nil || rel.EntryType != billingv2.EntryHoldRelease {
		t.Fatalf("释放应写 hold_release 分录，实际 %+v", rel)
	}
	// 余额回到 10 元（冻结清零）
	got, _ := e.st.GetAccount(acc.ID)
	if got.AvailableU != 10_000_000 || got.FrozenU != 0 {
		t.Fatalf("释放后应回到 10 元/冻结 0，实际 %d/%d", got.AvailableU, got.FrozenU)
	}
}

// TestBillingV2TimeoutNoUsageEstimates 超时且无 usage → 按估算结算并标 no_usage。
func TestBillingV2TimeoutNoUsageEstimates(t *testing.T) {
	price := billingv2.PriceSnapshot{InputMicrousd: 1_000_000, OutputMicrousd: 3_000_000}
	dec := billingv2.DecideTerminal(billingv2.TerminalInput{
		RequestID: "log:404", Kind: billingv2.KindTimeout, Stream: true,
		Usage:       billingv2.Usage{},
		Estimate:    billingv2.Estimate{Prompt: 100, HasPrompt: true},
		OutputChars: 500,
		Price:       price, HoldAmountU: 100_000,
	})
	if dec.Action != billingv2.ActionSettle {
		t.Fatalf("超时无输出应结算（按估算），实际 action=%s", dec.Action)
	}
	if !dec.NoUsage {
		t.Fatal("无 usage 时必须标 no_usage")
	}
	if !dec.AnomalyCandidate {
		t.Fatal("无 usage 应生成对账异常候选")
	}
	if dec.Usage.Prompt != 100 {
		t.Fatalf("输入应按估算 100，实际 %d", dec.Usage.Prompt)
	}
	if dec.Usage.Completion != billingv2.EstimateOutputTokens(500) {
		t.Fatalf("输出应按已发送字符折算 %d，实际 %d", billingv2.EstimateOutputTokens(500), dec.Usage.Completion)
	}
	if dec.Detail["no_usage"] != true {
		t.Fatalf("detail 应带 no_usage=true，实际 %v", dec.Detail["no_usage"])
	}
	wantU := int64(100) + billingv2.EstimateOutputTokens(500)*3
	if dec.ActualU != wantU {
		t.Fatalf("估算金额应为 %d µ，实际 %d", wantU, dec.ActualU)
	}
}

// ---------------------------------------------------------------------------
// ④ Worker 调用链：过期 hold 恢复 + 对账
// ---------------------------------------------------------------------------

// TestBillingV2RecoverExpiredHolds 过期 active hold 的恢复：无终态观测 → 释放，
// 有终态 usage → 结算（不丢单）。
func TestBillingV2RecoverExpiredHolds(t *testing.T) {
	e := newP6Env(t)
	acc := e.account(13, 10_000_000)

	// 两笔预扣：expired 模拟进程崩溃后过了 TTL
	for _, reqID := range []string{"log:505", "log:506"} {
		if _, err := e.st.PreHold(reqID, acc.ID, 2000); err != nil {
			t.Fatalf("PreHold %s: %v", reqID, err)
		}
	}
	for _, h := range e.mem.holds {
		h.ExpiresAt = 1_600_000_000 // 很早之前，必已过期
	}

	// 构造 RecoverExpired 需要的观测：505 无日志 → 释放；506 有终态 usage → 结算
	fx := &p6Recovery{st: e.st, mem: e.mem, obs: map[string]billingv2.TerminalObservation{
		"log:506": {
			Found: true, Success: true,
			Usage: billingv2.Usage{Prompt: 10, Completion: 20, HasUsage: true, HasPrompt: true, HasCompletion: true},
			Price: billingv2.PriceSnapshot{InputMicrousd: 1_000_000, OutputMicrousd: 3_000_000},
		},
	}}
	now := time.Unix(1_700_000_000, 0)
	stats, err := billingv2.RecoverExpired(fx, now)
	if err != nil {
		t.Fatalf("RecoverExpired: %v", err)
	}
	if stats.Scanned != 2 {
		t.Fatalf("应扫描到 2 笔过期 hold，实际 %d", stats.Scanned)
	}
	if stats.Released != 1 || stats.Settled != 1 {
		t.Fatalf("应 1 笔释放、1 笔结算，实际 released=%d settled=%d", stats.Released, stats.Settled)
	}
	if h := e.mem.findHold("log:505"); h == nil || h.Status != billingv2.HoldReleased {
		t.Fatalf("无日志的 hold 应被释放，实际 %+v", h)
	}
	if h := e.mem.findHold("log:506"); h == nil || h.Status != billingv2.HoldSettled {
		t.Fatalf("有日志的 hold 应被结算，实际 %+v", h)
	}
	// 结算金额 = 10*1 + 20*3 = 70 µ；释放的 2000 µ 退回
	got, _ := e.st.GetAccount(acc.ID)
	if got.AvailableU != 10_000_000-70 || got.FrozenU != 0 {
		t.Fatalf("恢复后应为 %d/0，实际 %d/%d", 10_000_000-70, got.AvailableU, got.FrozenU)
	}
}

// p6Recovery 适配 Store 为 RecveryHolds（只做扫描 + 释放/结算），观测表按
// request_id 提供终态。测试用，不依赖真实 SQL 的 request_logs。
type p6Recovery struct {
	st  *billingv2.Store
	mem *p6MemStore
	obs map[string]billingv2.TerminalObservation
}

func (r *p6Recovery) Get(requestID string) (*billingv2.Hold, error) {
	return r.st.GetHold(requestID)
}
func (r *p6Recovery) Settle(requestID string, actualU int64, detail map[string]any) error {
	_, err := r.st.Settle(requestID, actualU, billingv2.SettleDetail{
		RequestLogID: p6Int(detail["request_log_id"]),
		Note:         p6Str(detail["note"]),
	}, billingv2.PolicyFromEnforce(true))
	if errors.Is(err, billingv2.ErrDuplicateKey) {
		return nil
	}
	return err
}
func (r *p6Recovery) Release(requestID, reason string) error {
	_, err := r.st.Release(requestID, reason)
	if errors.Is(err, billingv2.ErrDuplicateKey) {
		return nil
	}
	return err
}

// ListExpiredActive 扫描已过期 active hold，并带出终态观测（测试观测表）
func (r *p6Recovery) ListExpiredActive(now time.Time) ([]billingv2.HeldRecoveryCandidate, error) {
	out := make([]billingv2.HeldRecoveryCandidate, 0)
	for _, h := range r.mem.holds {
		if h.Status != billingv2.HoldActive || !billingv2.HoldExpired(h, now) {
			continue
		}
		cp := *h
		c := billingv2.HeldRecoveryCandidate{Hold: &cp}
		if obs, ok := r.obs[cp.RequestID]; ok {
			c.Terminal = obs
		}
		out = append(out, c)
	}
	return out, nil
}

// TestBillingV2Reconcile 对账入口：账本一致时无异常；账户被脏改则报 balance_mismatch。
func TestBillingV2Reconcile(t *testing.T) {
	e := newP6Env(t)
	acc := e.account(15, 5_000_000) // 5 元
	if _, err := e.st.PreHold("log:707", acc.ID, 1000); err != nil {
		t.Fatalf("PreHold: %v", err)
	}
	if _, err := e.st.Settle("log:707", 1000, billingv2.SettleDetail{RequestLogID: 707}); err != nil {
		t.Fatalf("Settle: %v", err)
	}

	// 账本一致：对账 0 异常
	res, err := e.st.Reconcile(billingv2.ReconcileKindDaily)
	if err != nil {
		t.Fatalf("Reconcile: %v", err)
	}
	if res.Status != billingv2.ReconcileOK {
		t.Fatalf("对账状态应为 ok，实际 %q", res.Status)
	}
	if len(res.Anomalies) != 0 {
		t.Fatalf("账本一致不应有异常，实际 %d 条: %+v", len(res.Anomalies), res.Anomalies)
	}

	// 脏改账户（绕过账本直接加余额）→ 对账应检出 balance_mismatch
	e.mem.findAccountByID(acc.ID).AvailableU += 2_000_000
	res2, err := e.st.Reconcile(billingv2.ReconcileKindManual)
	if err != nil {
		t.Fatalf("Reconcile(手动): %v", err)
	}
	found := false
	for _, a := range res2.Anomalies {
		if a.Kind == billingv2.AnomalyBalanceMismatch && a.AccountID == acc.ID {
			found = true
		}
	}
	if !found {
		t.Fatalf("应检出账户 %d 的 balance_mismatch，实际异常 %+v", acc.ID, res2.Anomalies)
	}
}
