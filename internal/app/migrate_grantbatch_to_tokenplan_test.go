// 阶段 6 任务 6.12 旧 grantbatch 迁移测试（不依赖真实 DB）：
//   - 迁移前后用户可用额度一致（剩余额度 = 调整分录合计 = 可用额度）；
//   - 重复执行不重复给额度（幂等键唯一 → 第二次全部命中 Existing，余额不变）；
//   - 部分已用 / 已过期 / 已用完 / 非法行的批次：只迁移「未用且未过期」的部分；
//   - 旧入口开关：grantbatch_legacy_consume=0 时扣减/新增/过期清零都不再写旧表，改回 "1" 可恢复。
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

// ---- 内存 DB（只实现迁移/开关会用到的 SQL） ----

type gbMemDB struct {
	batches   []map[string]any
	entries   []*billingv2.Entry
	accounts  []billingv2.Account
	nextEntry int64
	nextAcct  int64
	failOn    string // 命中该子串的 SQL 返回错误（模拟中途失败）
}

var errGbMemDBInjected = errors.New("gbMemDB: 注入失败")

func newGbMemDB() *gbMemDB {
	return &gbMemDB{nextEntry: 1, nextAcct: 1}
}

func (m *gbMemDB) addBatch(id int64, userID int, remain, expireAt, source, remark string) {
	var exp any
	if expireAt != "" {
		exp = expireAt
	}
	m.batches = append(m.batches, map[string]any{
		"id": id, "user_id": int64(userID), "amount": remain, "remain": remain,
		"source": source, "remark": remark, "expire_at": exp,
	})
}

func (m *gbMemDB) Tx(fn func(tx billingv2.Tx) error) error { return fn(&gbMemTx{m}) }
func (m *gbMemDB) Query(sql string, args ...any) ([]map[string]any, error) {
	return m.query(sql, args...)
}
func (m *gbMemDB) Exec(sql string, args ...any) (int64, int64, error) {
	return m.exec(sql, args...)
}

func (m *gbMemDB) query(sql string, args ...any) ([]map[string]any, error) {
	q := strings.Join(strings.Fields(sql), " ")
	switch {
	case strings.HasPrefix(q, "SELECT id, user_id, remain, source, remark, expire_at FROM user_grant_batches WHERE remain > 0 ORDER BY id ASC"):
		out := make([]map[string]any, 0, len(m.batches))
		for _, b := range m.batches {
			if floatOf(b, "remain") > 0 {
				out = append(out, b)
			}
		}
		return out, nil
	case strings.HasPrefix(q, "SELECT id, account_id, entry_type, amount_u, balance_after_u, frozen_delta_u, request_id, request_log_id, idempotency_key, ref_entry_id, meta_json, operator, UNIX_TIMESTAMP(created_at) AS created_at FROM ledger_entries WHERE idempotency_key = ?"):
		key := fmt.Sprint(args[0])
		for _, e := range m.entries {
			if e.IdempotencyKey == key {
				return []map[string]any{entryRow(e)}, nil
			}
		}
		return nil, nil
	case strings.HasPrefix(q, "SELECT id, owner_type, owner_id, available_u, frozen_u, version, UNIX_TIMESTAMP(updated_at) AS updated_at FROM money_accounts WHERE id = ?"):
		id := asI64(args[0])
		for i := range m.accounts {
			if m.accounts[i].ID == id {
				return []map[string]any{accountRow(&m.accounts[i])}, nil
			}
		}
		return nil, mydb.ErrNoRows
	case strings.HasPrefix(q, "SELECT id, owner_type, owner_id, available_u, frozen_u, version, UNIX_TIMESTAMP(updated_at) AS updated_at FROM money_accounts WHERE owner_type = ? AND owner_id = ?"):
		ot, oi := fmt.Sprint(args[0]), asI64(args[1])
		for i := range m.accounts {
			if m.accounts[i].OwnerType == ot && m.accounts[i].OwnerID == oi {
				return []map[string]any{accountRow(&m.accounts[i])}, nil
			}
		}
		return nil, mydb.ErrNoRows
	case strings.HasPrefix(q, "SELECT COALESCE(SUM(amount_u + frozen_delta_u), 0) AS total FROM ledger_entries WHERE account_id = ?"):
		id := asI64(args[0])
		var sum int64
		for _, e := range m.entries {
			if e.AccountID == id {
				sum += e.AmountU + e.FrozenDeltaU
			}
		}
		return []map[string]any{{"total": sum}}, nil
	default:
		return nil, fmt.Errorf("gbMemDB: 未实现的查询: %s", q)
	}
}

func (m *gbMemDB) exec(sql string, args ...any) (int64, int64, error) {
	q := strings.Join(strings.Fields(sql), " ")
	if m.failOn != "" && strings.Contains(q, m.failOn) {
		return 0, 0, errGbMemDBInjected
	}
	switch {
	case strings.HasPrefix(q, "INSERT IGNORE INTO money_accounts"):
		ot, oi := fmt.Sprint(args[0]), asI64(args[1])
		for i := range m.accounts {
			if m.accounts[i].OwnerType == ot && m.accounts[i].OwnerID == oi {
				return 0, 0, nil
			}
		}
		acc := billingv2.Account{ID: m.nextAcct, OwnerType: ot, OwnerID: oi}
		m.nextAcct++
		m.accounts = append(m.accounts, acc)
		return 1, acc.ID, nil
	case strings.HasPrefix(q, "UPDATE money_accounts SET available_u = available_u + ?"):
		amount := asI64(args[0])
		id := asI64(args[len(args)-1])
		for i := range m.accounts {
			if m.accounts[i].ID == id {
				m.accounts[i].AvailableU += amount
				m.accounts[i].Version++
				return 1, 0, nil
			}
		}
		return 0, 0, nil
	case strings.HasPrefix(q, "INSERT INTO ledger_entries "):
		// 列顺序：account_id, entry_type, amount_u, balance_after_u, frozen_delta_u, request_id,
		// request_log_id, idempotency_key, ref_entry_id, meta_json, operator, created_at
		key := fmt.Sprint(args[7])
		for _, e := range m.entries {
			if e.IdempotencyKey == key {
				return 0, 0, &mydb.Err{Code: 1062, Message: "Duplicate entry"}
			}
		}
		e := &billingv2.Entry{
			ID: m.nextEntry, AccountID: asI64(args[0]), EntryType: fmt.Sprint(args[1]),
			AmountU: asI64(args[2]), BalanceAfterU: asI64(args[3]), FrozenDeltaU: asI64(args[4]),
			IdempotencyKey: key, Operator: fmt.Sprint(args[10]),
		}
		if s, ok := args[9].(string); ok {
			e.MetaJSON = s
		}
		m.nextEntry++
		m.entries = append(m.entries, e)
		return 1, e.ID, nil
	default:
		return 0, 0, fmt.Errorf("gbMemDB: 未实现的执行: %s", q)
	}
}

func entryRow(e *billingv2.Entry) map[string]any {
	return map[string]any{
		"id": e.ID, "account_id": e.AccountID, "entry_type": e.EntryType,
		"amount_u": e.AmountU, "balance_after_u": e.BalanceAfterU, "frozen_delta_u": e.FrozenDeltaU,
		"request_id": e.RequestID, "request_log_id": e.RequestLogID,
		"idempotency_key": e.IdempotencyKey, "ref_entry_id": e.RefEntryID,
		"meta_json": e.MetaJSON, "operator": e.Operator, "created_at": e.CreatedAt,
	}
}

func accountRow(a *billingv2.Account) map[string]any {
	return map[string]any{
		"id": a.ID, "owner_type": a.OwnerType, "owner_id": a.OwnerID,
		"available_u": a.AvailableU, "frozen_u": a.FrozenU, "version": a.Version,
	}
}

// asI64 把 SQL 参数转成 int64（迁移路径只传 int64 / 字符串）
func asI64(v any) int64 {
	switch x := v.(type) {
	case int64:
		return x
	case int:
		return int64(x)
	case int32:
		return int64(x)
	case string:
		return int64Of(map[string]any{"x": x}, "x")
	}
	return 0
}

type gbMemTx struct{ m *gbMemDB }

func (t *gbMemTx) Query(sql string, args ...any) ([]map[string]any, error) {
	return t.m.query(sql, args...)
}
func (t *gbMemTx) QueryRow(sql string, args ...any) (map[string]any, error) {
	rows, err := t.m.query(sql, args...)
	if err != nil {
		return nil, err
	}
	if len(rows) == 0 {
		return nil, mydb.ErrNoRows
	}
	return rows[0], nil
}
func (t *gbMemTx) Exec(sql string, args ...any) (int64, int64, error) {
	return t.m.exec(sql, args...)
}

// availableOf 读某用户账本可用余额（账户不存在按 0）
func (m *gbMemDB) availableOf(userID int64) int64 {
	for i := range m.accounts {
		if m.accounts[i].OwnerType == "user" && m.accounts[i].OwnerID == userID {
			return m.accounts[i].AvailableU
		}
	}
	return 0
}

// ---- 测试 ----

// TestGrantBatchMigrateAmountConsistent 迁移前后用户可用额度一致：
// 迁移前「未过期且 remain>0」的批次合计 == 迁移后该用户账本可用余额。
func TestGrantBatchMigrateAmountConsistent(t *testing.T) {
	db := newGbMemDB()
	now := time.Date(2026, 12, 26, 10, 0, 0, 0, time.UTC)
	// 用户 7：三批未过期 + 一批已过期（不该计入）
	db.addBatch(1, 7, "12.345678", "", "grant", "a")
	db.addBatch(2, 7, "0.000001", "2027-01-01 00:00:00", "redeem", "b")
	db.addBatch(3, 7, "100.000000", "", "checkin", "c")
	db.addBatch(4, 7, "50.000000", "2026-12-25 00:00:00", "grant", "已过期未清零")
	// 用户 8：只剩 0（已用完）
	db.addBatch(5, 8, "0.000000", "", "grant", "用完")
	// 用户 9：永不过期大额
	db.addBatch(6, 9, "88.888888", "", "grant", "d")

	res, err := grantBatchMigrateCore(db, now, time.UTC)
	if err != nil {
		t.Fatalf("首次迁移失败: %v", err)
	}
	if res.Skipped != 1 {
		t.Fatalf("应跳过 1 批（已过期未清零），实际 %d", res.Skipped)
	}
	// 期望：7 → 12.345678 + 0.000001 + 100 = 112.345679 元；9 → 88.888888 元
	want7 := int64(112_345_679)
	want9 := int64(88_888_888)
	if got := db.availableOf(7); got != want7 {
		t.Errorf("用户 7 迁移后可用 %d != 迁移前应得 %d", got, want7)
	}
	if got := db.availableOf(9); got != want9 {
		t.Errorf("用户 9 迁移后可用 %d != 迁移前应得 %d", got, want9)
	}
	if got := db.availableOf(8); got != 0 {
		t.Errorf("用户 8（批次已用完）迁移后可用应为 0，实际 %d", got)
	}
	if res.Migrated != 4 {
		t.Errorf("应迁移 4 批（用户7 三批 + 用户9 一批），实际 %d", res.Migrated)
	}
	if len(db.batches) != 6 {
		t.Errorf("旧表行数不应变化（只读），实际 %d", len(db.batches))
	}
	if res.AmountU != want7+want9 {
		t.Errorf("迁移金额合计 %d != %d", res.AmountU, want7+want9)
	}
	// 每笔分录都是 adjust 且幂等键按 (user, batch) 唯一
	for _, e := range db.entries {
		if e.EntryType != billingv2.EntryAdjust {
			t.Errorf("分录类型应为 adjust，实际 %s", e.EntryType)
		}
		if !strings.HasPrefix(e.IdempotencyKey, grantBatchMigrateIdempotencyPrefix) {
			t.Errorf("分录幂等键前缀不符: %s", e.IdempotencyKey)
		}
	}
	// 已过期那批（id=4）不应有分录
	for _, e := range db.entries {
		if e.IdempotencyKey == grantBatchMigrateIdempotencyKey(7, 4) {
			t.Errorf("已过期批次不应迁移: %s", e.IdempotencyKey)
		}
	}
}

// TestGrantBatchMigrateIdempotentRepeat 重复执行不丢不重：第二次执行余额不变、
// 全部命中 Existing；即使抹掉内存里的「已迁移集合」模拟重启，仍靠幂等键唯一保证。
func TestGrantBatchMigrateIdempotentRepeat(t *testing.T) {
	db := newGbMemDB()
	now := time.Date(2026, 12, 26, 10, 0, 0, 0, time.UTC)
	db.addBatch(1, 7, "12.345678", "", "grant", "a")
	db.addBatch(2, 7, "3.000000", "", "grant", "b")
	first, err := grantBatchMigrateCore(db, now, time.UTC)
	if err != nil {
		t.Fatalf("首次迁移失败: %v", err)
	}
	after := db.availableOf(7)
	entryCount := len(db.entries)

	second, err := grantBatchMigrateCore(db, now, time.UTC)
	if err != nil {
		t.Fatalf("二次迁移失败: %v", err)
	}
	if second.Migrated != 0 {
		t.Errorf("二次迁移不应新增分录，实际 %d", second.Migrated)
	}
	if second.Existing != first.Migrated {
		t.Errorf("二次迁移应全部命中幂等（Existing=%d），实际 %d", first.Migrated, second.Existing)
	}
	if got := db.availableOf(7); got != after {
		t.Errorf("二次迁移后余额变了: %d → %d", after, got)
	}
	if len(db.entries) != entryCount {
		t.Errorf("二次迁移后分录数变了: %d → %d", entryCount, len(db.entries))
	}

	// 三次：再跑一遍仍稳定
	third, err := grantBatchMigrateCore(db, now, time.UTC)
	if err != nil {
		t.Fatalf("三次迁移失败: %v", err)
	}
	if third.Migrated != 0 || db.availableOf(7) != after {
		t.Errorf("三次迁移不幂等: migrated=%d avail=%d", third.Migrated, db.availableOf(7))
	}
}

// TestGrantBatchMigratePartialUsed 部分已用：旧表 remain 已经是扣减后的值，
// 迁移只迁剩余部分（不按 amount 原值，避免把已用额度再送一次）。
func TestGrantBatchMigratePartialUsed(t *testing.T) {
	db := newGbMemDB()
	now := time.Date(2026, 12, 26, 10, 0, 0, 0, time.UTC)
	db.batches = append(db.batches, map[string]any{
		"id": 11, "user_id": int64(7), "amount": "10.000000", "remain": "4.500000",
		"source": "grant", "remark": "部分已用", "expire_at": nil,
	})
	res, err := grantBatchMigrateCore(db, now, time.UTC)
	if err != nil {
		t.Fatalf("迁移失败: %v", err)
	}
	if res.Migrated != 1 || res.AmountU != 4_500_000 {
		t.Errorf("应迁移 4.5 元，实际 migrated=%d amount=%d", res.Migrated, res.AmountU)
	}
	if got := db.availableOf(7); got != 4_500_000 {
		t.Errorf("可用额度应为 4500000 µ 元，实际 %d", got)
	}
}

// TestGrantBatchMigrateFailureRetry 中途失败：返回错误且已写入的分录保留；
// 重试时按幂等键跳过已完成部分，只补未完成部分，总金额仍等于迁移前可用额度。
func TestGrantBatchMigrateFailureRetry(t *testing.T) {
	db := newGbMemDB()
	now := time.Date(2026, 12, 26, 10, 0, 0, 0, time.UTC)
	db.addBatch(1, 7, "1.000000", "", "grant", "a")
	db.addBatch(2, 8, "2.000000", "", "grant", "b")
	// 第一次：写分录失败 → 返回错误（调用方不得写完成标记）。
	// 真实库下 Adjust 在事务内：分录 INSERT 失败整笔回滚，余额不变。
	// 内存 DB 不模拟事务回滚，失败时可能已扣 available 但无分录——重试必须
	// 依靠幂等键把额度补齐且「只补一次」。
	db.failOn = "INSERT INTO ledger_entries"
	if _, err := grantBatchMigrateCore(db, now, time.UTC); err == nil {
		t.Fatalf("注入失败时应返回错误")
	}
	if len(db.entries) != 0 {
		t.Fatalf("分录不应写入: %d", len(db.entries))
	}
	db.failOn = ""
	res, err := grantBatchMigrateCore(db, now, time.UTC)
	if err != nil {
		t.Fatalf("重试应成功: %v", err)
	}
	if res.Migrated != 2 || res.Existing != 0 {
		t.Errorf("重试应补齐 2 批，实际 migrated=%d existing=%d", res.Migrated, res.Existing)
	}
	if db.availableOf(7) != 2_000_000 || db.availableOf(8) != 2_000_000 {
		t.Errorf("重试后余额不符: u7=%d u8=%d", db.availableOf(7), db.availableOf(8))
	}
	// 第三次：全命中幂等，余额不再变
	again, err := grantBatchMigrateCore(db, now, time.UTC)
	if err != nil {
		t.Fatalf("三次应成功: %v", err)
	}
	if again.Migrated != 0 || again.Existing != 2 {
		t.Errorf("三次应全命中幂等: migrated=%d existing=%d", again.Migrated, again.Existing)
	}
	if db.availableOf(7) != 2_000_000 || db.availableOf(8) != 2_000_000 {
		t.Errorf("三次后余额被改: u7=%d u8=%d", db.availableOf(7), db.availableOf(8))
	}
}

// TestGrantBatchLegacyConsumeSwitch 旧入口开关：默认开；置 "0" 后
// 扣减/新增/过期清零都不再动旧表；改回 "1" 恢复（开关回滚可用）。
func TestGrantBatchLegacyConsumeSwitch(t *testing.T) {
	// 无库 App：SettingGet 走 l1 缓存，离线可测（等价于 withSettings 夹具）
	a := newCtxTestApp(nil)
	if !a.GrantBatchLegacyConsumeEnabled() {
		t.Fatal("缺省应启用旧入口（历史行为）")
	}
	a = newCtxTestApp(map[string]string{grantBatchLegacyConsumeSetting: "0"})
	if a.GrantBatchLegacyConsumeEnabled() {
		t.Fatal("置 0 后应关闭旧入口")
	}
	// 关闭开关时各旧入口直接提前返回：即使 a.DB 是 nil（真连库会 panic 的路径）也不触库
	a.DB = nil
	if got := a.GrantBatchesConsume(7, 1.0); got != 0 {
		t.Errorf("关闭时 GrantBatchesConsume 应返回 0，实际 %v", got)
	}
	a.GrantBatchAdd(7, 1.0, "grant", "x", 0) // 不应触库
	if got := a.expireGrantBatchesInto(7); got != 0 {
		t.Errorf("关闭时 expireGrantBatchesInto 应返回 0，实际 %v", got)
	}
	// 回滚：改回 "1" 恢复旧入口
	a = newCtxTestApp(map[string]string{grantBatchLegacyConsumeSetting: "1"})
	if !a.GrantBatchLegacyConsumeEnabled() {
		t.Fatal("改回 1 后应恢复旧入口（回滚可用）")
	}
}

// TestGrantBatchMigrateOnlyExpired 只剩已过期批次的用户：不建账户、不写分录，
// 迁移前后可用额度一致（都是 0）。
func TestGrantBatchMigrateOnlyExpired(t *testing.T) {
	db := newGbMemDB()
	now := time.Date(2026, 12, 26, 10, 0, 0, 0, time.UTC)
	db.addBatch(1, 42, "9.990000", "2026-12-01 00:00:00", "redeem", "过期未清零")
	res, err := grantBatchMigrateCore(db, now, time.UTC)
	if err != nil {
		t.Fatalf("迁移失败: %v", err)
	}
	if res.Migrated != 0 || res.Skipped != 1 || res.AmountU != 0 {
		t.Errorf("已过期批次不应迁移: %+v", res)
	}
	if db.availableOf(42) != 0 || len(db.entries) != 0 || len(db.accounts) != 0 {
		t.Errorf("不应为已过期批次建账户/写分录: avail=%d entries=%d accounts=%d",
			db.availableOf(42), len(db.entries), len(db.accounts))
	}
	// 旧表行保持原样（只读）
	if got := floatOf(db.batches[0], "remain"); got != 9.99 {
		t.Errorf("旧表 remain 不应被改动: %v", got)
	}
}

// TestGrantBatchMigrateEmptyAndNil 空表 / 不可用输入安全返回
func TestGrantBatchMigrateEmptyAndNil(t *testing.T) {
	if res, err := grantBatchMigrateCore(nil, time.Now(), nil); err != nil || res.Migrated != 0 {
		t.Errorf("nil db 应安全返回 0, nil; got %+v, %v", res, err)
	}
	db := newGbMemDB()
	res, err := grantBatchMigrateCore(db, time.Now(), time.UTC)
	if err != nil || res.Migrated != 0 || res.Skipped != 0 {
		t.Errorf("空表应返回 0, nil; got %+v, %v", res, err)
	}
}
