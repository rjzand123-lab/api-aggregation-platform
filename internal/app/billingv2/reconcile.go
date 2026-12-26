// 对账与异常检测（p6-billing-tokenplan §4.3、§6.2、任务 6.9）。
// 每项差异落一条 finance_anomalies：balance_mismatch（available_u + frozen_u ≠ SUM(amount_u + frozen_delta_u)）、orphan_hold（过期仍 active）、
// missing_settle（成功且有 hold 却未结算/释放）、settle_no_request（有结算无请求）、negative_balance、
// plan_overdraw（套餐 used + reserved 与消费明细不符或超 quota）、snapshot_missing。修复只写调整分录（entry_type=adjust，
// 幂等键 reconcile:fix:<anomaly>），不直接 UPDATE money_accounts；其余类型交人工（Reverse）或 Worker（orphan_hold）。详见 ADR 0006 §7。
package billingv2

import (
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"
)

// 对账 run 类型与状态
const (
	ReconcileKindDaily  = "daily"
	ReconcileKindManual = "manual"

	ReconcileOK     = "ok"
	ReconcileFailed = "failed"
)

// 异常类型（finance_anomalies.kind）
const (
	AnomalyBalanceMismatch = "balance_mismatch"
	AnomalyOrphanHold      = "orphan_hold"
	AnomalyMissingSettle   = "missing_settle"
	AnomalySettleNoRequest = "settle_no_request"
	AnomalyNegativeBalance = "negative_balance"
	AnomalyPlanOverdraw    = "plan_overdraw"
	AnomalySnapshotMissing = "snapshot_missing"
)

// 异常严重级别
const (
	SeverityInfo     = "info"
	SeverityWarning  = "warning"
	SeverityCritical = "critical"
)

// 异常状态
const (
	AnomalyOpen     = "open"
	AnomalyResolved = "resolved"
	AnomalyIgnored  = "ignored"
)

// Anomaly 对账异常（finance_anomalies 一行）
type Anomaly struct {
	ID         int64  `json:"id"`
	RunID      int64  `json:"run_id"`
	Kind       string `json:"kind"`
	Severity   string `json:"severity"`
	AccountID  int64  `json:"account_id"`
	UserID     int64  `json:"user_id,omitempty"`
	RequestID  string `json:"request_id,omitempty"`
	DetailJSON string `json:"detail_json"`
	Status     string `json:"status"`
	Resolution string `json:"resolution,omitempty"`
	ResolvedBy string `json:"resolved_by,omitempty"`
	ResolvedAt int64  `json:"resolved_at,omitempty"`
	CreatedAt  int64  `json:"created_at"`
}

// ReconcileSummary 一次对账的汇总（reconciliation_runs.summary_json）
type ReconcileSummary struct {
	AccountsChecked  int            `json:"accounts_checked"`
	HoldsChecked     int            `json:"holds_checked"`
	LogsChecked      int            `json:"logs_checked"`
	SnapshotsChecked int            `json:"snapshots_checked"`
	PlansChecked     int            `json:"plans_checked"`
	ByKind           map[string]int `json:"by_kind"`
	Anomalies        int            `json:"anomalies"`
}

// ReconcileResult 对账结果
type ReconcileResult struct {
	RunID     int64            `json:"run_id"`
	Kind      string           `json:"kind"`
	Status    string           `json:"status"`
	Summary   ReconcileSummary `json:"summary"`
	Anomalies []*Anomaly       `json:"anomalies"`
}

// ReconcileOptions 对账选项
type ReconcileOptions struct {
	// Now 对账时刻（零值用 store 时钟）
	Now time.Time
}

// SQL 清单
const (
	sqlRecInsertRun = "INSERT INTO reconciliation_runs (kind, status, started_at, finished_at, summary_json, anomaly_count) " +
		"VALUES (?, ?, ?, ?, '', 0)"
	sqlRecFinishRun = "UPDATE reconciliation_runs SET status = ?, finished_at = ?, summary_json = ?, anomaly_count = ? WHERE id = ?"
	sqlRecGetRun    = "SELECT id, kind, status, started_at, finished_at, summary_json, anomaly_count FROM reconciliation_runs WHERE id = ?"
	sqlRecListRuns  = "SELECT id, kind, status, started_at, finished_at, summary_json, anomaly_count FROM reconciliation_runs ORDER BY id DESC LIMIT ?"

	sqlAnomInsert = "INSERT INTO finance_anomalies (run_id, kind, severity, account_id, user_id, request_id, detail_json, status, created_at) " +
		"VALUES (?, ?, ?, ?, ?, ?, ?, 'open', ?)"
	sqlAnomList = "SELECT id, run_id, kind, severity, account_id, user_id, request_id, detail_json, status, " +
		"resolution, resolved_by, resolved_at, created_at FROM finance_anomalies"
	sqlAnomGet = "SELECT id, run_id, kind, severity, account_id, user_id, request_id, detail_json, status, " +
		"resolution, resolved_by, resolved_at, created_at FROM finance_anomalies WHERE id = ?"
	sqlAnomResolve = "UPDATE finance_anomalies SET status = ?, resolution = ?, resolved_by = ?, resolved_at = ? WHERE id = ? AND status = 'open'"

	sqlAllAccounts  = "SELECT id, owner_type, owner_id, available_u, frozen_u FROM money_accounts ORDER BY id ASC"
	sqlAllHolds     = "SELECT id, request_id, account_id, amount_u, status, UNIX_TIMESTAMP(created_at) AS created_at, UNIX_TIMESTAMP(updated_at) AS updated_at, UNIX_TIMESTAMP(expires_at) AS expires_at, UNIX_TIMESTAMP(lease_until) AS lease_until FROM holds"
	sqlExpiredHolds = "SELECT id, request_id, account_id, amount_u, status, UNIX_TIMESTAMP(created_at) AS created_at, UNIX_TIMESTAMP(updated_at) AS updated_at, UNIX_TIMESTAMP(expires_at) AS expires_at, UNIX_TIMESTAMP(lease_until) AS lease_until " +
		"FROM holds ORDER BY id ASC"

	sqlSettledLogsWithoutSettle = "SELECT l.request_id FROM request_logs l " +
		"JOIN holds h ON h.request_id = l.request_id " +
		"WHERE l.success = 1 AND h.status = 'active' AND (l.billing_status IS NULL OR l.billing_status NOT IN ('settled','released','failed')) " +
		"AND h.created_at < ? ORDER BY l.id ASC LIMIT 500"

	// 用 NOT EXISTS 而不是 LEFT JOIN IS NULL：后者会立即把 varchar(64) 列的
	// 序规则带到 e.request_id 比较上（测试内存库按字符串判定易漏匹配），
	// 且 NOT EXISTS 在搭配索引时是半连接，计划更稳。
	sqlEntriesSettleNoRequest = "SELECT e.request_id, e.id, e.entry_type FROM ledger_entries e " +
		"WHERE e.entry_type IN ('settle','hold_release') AND e.request_id IS NOT NULL AND e.request_id <> '' " +
		"AND NOT EXISTS (SELECT 1 FROM request_logs l WHERE l.request_id = e.request_id) " +
		"AND e.created_at >= ? AND e.created_at < ? LIMIT 500"

	sqlLogsWithSnapshot = "SELECT l.request_id, l.price_snapshot_id, l.id FROM request_logs l " +
		"LEFT JOIN price_snapshots s ON s.id = l.price_snapshot_id " +
		"WHERE l.price_snapshot_id IS NOT NULL AND l.price_snapshot_id > 0 AND s.id IS NULL " +
		"AND l.created_at >= ? AND l.created_at < ? LIMIT 500"

	sqlPlansReconcile = "SELECT p.id, p.user_id, p.quota_tokens_total, p.quota_tokens_used, p.quota_tokens_reserved, " +
		"COALESCE((SELECT SUM(c.billed_tokens) FROM token_plan_consumptions c WHERE c.purchase_id = p.id), 0) AS used_detail " +
		"FROM token_plan_purchases p WHERE p.status <> 'refunded' LIMIT 5000"
)

func anomalyFromRow(m map[string]any) *Anomaly {
	return &Anomaly{
		ID:         valInt(m, "id"),
		RunID:      valInt(m, "run_id"),
		Kind:       valStr(m, "kind"),
		Severity:   valStr(m, "severity"),
		AccountID:  valInt(m, "account_id"),
		UserID:     valInt(m, "user_id"),
		RequestID:  valStr(m, "request_id"),
		DetailJSON: valStr(m, "detail_json"),
		Status:     valStr(m, "status"),
		Resolution: valStr(m, "resolution"),
		ResolvedBy: valStr(m, "resolved_by"),
		ResolvedAt: valInt(m, "resolved_at"),
		CreatedAt:  valInt(m, "created_at"),
	}
}

// ReconcileRun 一次对账记录
type ReconcileRun struct {
	ID           int64
	Kind         string
	Status       string
	StartedAt    int64
	FinishedAt   int64
	SummaryJSON  string
	AnomalyCount int64
}

// Reconcile 执行一次对账：检测差异 → 写 finance_anomalies → 写 reconciliation_runs。
//
// 检测只读，不改任何账户；修复（FixAnomaly）另行显式调用。所有检测查询
// 失败时本次 run 记为 failed 并返回错误（不静默放过差异）。
func (s *Store) Reconcile(kind string, opts ...ReconcileOptions) (*ReconcileResult, error) {
	if s == nil || s.db == nil {
		return nil, errors.New("billingv2: store 未初始化")
	}
	if kind == "" {
		kind = ReconcileKindManual
	}
	now := s.clock()
	if len(opts) > 0 && !opts[0].Now.IsZero() {
		now = opts[0].Now
	}
	nowUnix := now.Unix()

	_, runID, err := s.db.Exec(sqlRecInsertRun, kind, "running", nowUnix, nowUnix)
	if err != nil {
		return nil, fmt.Errorf("billingv2: 建对账 run 失败: %w", err)
	}
	res := &ReconcileResult{
		RunID:   runID,
		Kind:    kind,
		Summary: ReconcileSummary{ByKind: map[string]int{}},
	}

	anomalies, sum, rerr := s.detectAnomalies(runID, nowUnix)
	if rerr != nil {
		res.Status = ReconcileFailed
		_, _, _ = s.db.Exec(sqlRecFinishRun, ReconcileFailed, s.clock().Unix(), toJSON(sum), int64(len(anomalies)), runID)
		return res, rerr
	}
	sum.ByKind = map[string]int{}
	for _, a := range anomalies {
		sum.ByKind[a.Kind]++
	}
	sum.Anomalies = len(anomalies)
	res.Status = ReconcileOK
	res.Summary = sum
	res.Anomalies = anomalies
	if _, _, err := s.db.Exec(sqlRecFinishRun, ReconcileOK, s.clock().Unix(), toJSON(sum), int64(len(anomalies)), runID); err != nil {
		return res, fmt.Errorf("billingv2: 写对账结果失败: %w", err)
	}
	return res, nil
}

func toJSON(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		return "{}"
	}
	return string(b)
}

// detectAnomalies 逐项检测并落 finance_anomalies（返回写入的异常列表）
func (s *Store) detectAnomalies(runID, nowUnix int64) ([]*Anomaly, ReconcileSummary, error) {
	var sum ReconcileSummary
	var out []*Anomaly

	insert := func(kind, severity string, accountID, userID int64, reqID string, detail map[string]any) error {
		_, lastID, err := s.db.Exec(sqlAnomInsert, runID, kind, severity, accountID, userID,
			truncate(reqID, 64), toJSON(detail), s.clock().Unix())
		if err != nil {
			return err
		}
		a := &Anomaly{RunID: runID, Kind: kind, Severity: severity, AccountID: accountID,
			UserID: userID, RequestID: reqID, DetailJSON: toJSON(detail), Status: AnomalyOpen,
			CreatedAt: s.clock().Unix()}
		if lastID > 0 {
			a.ID = lastID
			out = append(out, a)
		} else {
			// 驱动未返回自增 id：回查刚写入的行
			if rows, qerr := s.db.Query(sqlAnomList + " ORDER BY id DESC LIMIT 1"); qerr == nil && len(rows) > 0 {
				if got := anomalyFromRow(rows[0]); got.RunID == runID && got.Kind == kind {
					a.ID = got.ID
					out = append(out, a)
				}
			}
		}
		return nil
	}

	// ① 账户余额 vs 账本净额（available + frozen == SUM(amount_u + frozen_delta_u)）
	rows, err := s.db.Query(sqlAllAccounts)
	if err != nil {
		return nil, sum, fmt.Errorf("billingv2: 查账户失败: %w", err)
	}
	for _, r := range rows {
		sum.AccountsChecked++
		acc := accountFromRow(r)
		ledgerSum, err := s.AccountLedgerSum(acc.ID)
		if err != nil {
			return nil, sum, fmt.Errorf("billingv2: 查账本净额失败: %w", err)
		}
		if acc.TotalU() != ledgerSum {
			if ownerUserID(acc) > 0 {
				sum.Anomalies++
			}
			if err := insert(AnomalyBalanceMismatch, SeverityCritical, acc.ID, ownerUserID(acc), "", map[string]any{
				"account_total_u": acc.TotalU(), "available_u": acc.AvailableU, "frozen_u": acc.FrozenU,
				"ledger_sum_u": ledgerSum, "diff_u": acc.TotalU() - ledgerSum,
			}); err != nil {
				return nil, sum, err
			}
		}
		if acc.AvailableU < 0 || acc.TotalU() < 0 || ledgerSum < 0 {
			detail := map[string]any{"available_u": acc.AvailableU, "frozen_u": acc.FrozenU, "ledger_sum_u": ledgerSum}
			sev := SeverityWarning
			if acc.TotalU() < 0 {
				sev = SeverityCritical
			}
			if err := insert(AnomalyNegativeBalance, sev, acc.ID, ownerUserID(acc), "", detail); err != nil {
				return nil, sum, err
			}
		}
	}

	// ② 过期仍 active 的 hold（孤儿 hold）
	hrows, err := s.db.Query(sqlExpiredHolds)
	if err != nil {
		return nil, sum, fmt.Errorf("billingv2: 查 hold 失败: %w", err)
	}
	nowT := time.Unix(nowUnix, 0).UTC()
	for _, r := range hrows {
		h := holdLiteFromRow(r)
		if h.Status != HoldActive {
			continue
		}
		sum.HoldsChecked++
		if HoldExpired(h, nowT) {
			if err := insert(AnomalyOrphanHold, SeverityWarning, h.AccountID, 0, h.RequestID, map[string]any{
				"amount_u": h.AmountU, "expires_at": h.ExpiresAt, "created_at": h.CreatedAt,
			}); err != nil {
				return nil, sum, err
			}
		}
	}

	// ③ 成功但无结算（已有 hold、request_logs 成功、billing_status 未结算/未释放/未失败）
	// 只看创建时间早于 1 小时的 hold，避免把在途请求当异常。
	cutoff := nowUnix - int64(defaultHoldTTL.Seconds())
	lrows, err := s.db.Query(sqlSettledLogsWithoutSettle, cutoff)
	if err != nil {
		return nil, sum, fmt.Errorf("billingv2: 查成功未结算失败: %w", err)
	}
	for _, r := range lrows {
		sum.LogsChecked++
		reqID := valStr(r, "request_id")
		if err := insert(AnomalyMissingSettle, SeverityWarning, 0, 0, reqID, map[string]any{"reason": "success_without_settle"}); err != nil {
			return nil, sum, err
		}
	}

	// ④ 有结算无请求（近 1 天内的结算/释放分录，request_logs 无记录）
	erows, err := s.db.Query(sqlEntriesSettleNoRequest, nowUnix-86400, nowUnix+60)
	if err != nil {
		return nil, sum, fmt.Errorf("billingv2: 查有结算无请求失败: %w", err)
	}
	for _, r := range erows {
		reqID := valStr(r, "request_id")
		if err := insert(AnomalySettleNoRequest, SeverityWarning, 0, 0, reqID, map[string]any{
			"entry_id": valInt(r, "id"), "entry_type": valStr(r, "entry_type"),
		}); err != nil {
			return nil, sum, err
		}
	}

	// ⑤ 价格快照缺失（request_logs 引用快照 id 但快照不存在；近 1 天）
	srows, err := s.db.Query(sqlLogsWithSnapshot, nowUnix-86400, nowUnix+60)
	if err != nil {
		return nil, sum, fmt.Errorf("billingv2: 查快照缺失失败: %w", err)
	}
	for _, r := range srows {
		sum.SnapshotsChecked++
		reqID := valStr(r, "request_id")
		if err := insert(AnomalySnapshotMissing, SeverityCritical, 0, 0, reqID, map[string]any{
			"price_snapshot_id": valInt(r, "price_snapshot_id"), "request_log_id": valInt(r, "id"),
		}); err != nil {
			return nil, sum, err
		}
	}

	// ⑥ TokenPlan 额度核对：used + reserved vs 消费明细合计；used+reserved <= total
	prows, err := s.db.Query(sqlPlansReconcile)
	if err != nil {
		// tokenplan 表可能尚未建（安装早期）：忽略该类差异而不是整次失败——
		// 连线前（billing_v2 未启用）token_plan_purchases 为空，查到错说明表缺失。
		if !strings.Contains(err.Error(), "doesn't exist") && !strings.Contains(err.Error(), "does not exist") {
			return nil, sum, fmt.Errorf("billingv2: 查套餐核对失败: %w", err)
		}
		prows = nil
	}
	for _, r := range prows {
		sum.PlansChecked++
		pid := valInt(r, "id")
		used := valInt(r, "quota_tokens_used")
		reserved := valInt(r, "quota_tokens_reserved")
		total := valInt(r, "quota_tokens_total")
		detailUsed := valInt(r, "used_detail")
		if used != detailUsed || used+reserved > total {
			sev := SeverityWarning
			if used+reserved > total {
				sev = SeverityCritical
			}
			if err := insert(AnomalyPlanOverdraw, sev, 0, valInt(r, "user_id"), fmt.Sprintf("plan:%d", pid), map[string]any{
				"purchase_id": pid, "quota_tokens_total": total, "quota_tokens_used": used,
				"quota_tokens_reserved": reserved, "consumed_detail_tokens": detailUsed,
			}); err != nil {
				return nil, sum, err
			}
		}
	}

	return out, sum, nil
}

// ownerUserID 账户归属为 user 时返回用户 id（其余 0）
func ownerUserID(acc *Account) int64 {
	if acc != nil && acc.OwnerType == OwnerUser {
		return acc.OwnerID
	}
	return 0
}

// holdLiteFromRow 对账用轻量 hold 行（与 HoldExpired 需要的字段一致）
func holdLiteFromRow(m map[string]any) *Hold {
	return &Hold{
		ID:         valInt(m, "id"),
		RequestID:  valStr(m, "request_id"),
		AccountID:  valInt(m, "account_id"),
		AmountU:    valInt(m, "amount_u"),
		Status:     valStr(m, "status"),
		CreatedAt:  valInt(m, "created_at"),
		UpdatedAt:  valInt(m, "updated_at"),
		ExpiresAt:  valInt(m, "expires_at"),
		LeaseUntil: valInt(m, "lease_until"),
	}
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n]
}

// FixAnomaly 处理一条异常（只写调整/冲正分录，绝不直接改余额字段）。
//
// balance_mismatch 不能自动修：Adjust 同时改 available 与账本净额，差额 A-S 写任何分录后都不变
// （(A+d)-(S+d) == A-S）；只能交管理员人工追查后带 resolution 说明标记 resolved（不自动动账）。
// 当前可自动修复的类型：无（switch 保留为将来扩展点）。其余类型必须带 resolution，否则 ErrInvalid。
func (s *Store) FixAnomaly(anomalyID int64, operator, resolution string) (*Entry, error) {
	if s == nil || s.db == nil {
		return nil, errors.New("billingv2: store 未初始化")
	}
	rows, err := s.db.Query(sqlAnomGet, anomalyID)
	if err != nil {
		return nil, err
	}
	if len(rows) == 0 {
		return nil, ErrNotFound
	}
	a := anomalyFromRow(rows[0])
	if a.Status != AnomalyOpen {
		return nil, fmt.Errorf("%w: 异常 %d 已处理（%s）", ErrConflict, anomalyID, a.Status)
	}
	if strings.TrimSpace(resolution) == "" {
		return nil, fmt.Errorf("%w: 异常 %s 需人工处理说明（resolution）", ErrInvalid, a.Kind)
	}
	now := s.nowUnix()
	if _, _, err := s.db.Exec(sqlAnomResolve, AnomalyResolved, truncate(resolution, 255), truncate(operator, 64), now, anomalyID); err != nil {
		return nil, err
	}
	return nil, nil
}

func nonEmpty(a, b string) string {
	if strings.TrimSpace(a) != "" {
		return a
	}
	return b
}

// AnomalyFilter 列表筛选
type AnomalyFilter struct {
	Status string
	Kind   string
	Limit  int
}

// ListAnomalies 查异常列表（id 降序）
func (s *Store) ListAnomalies(f AnomalyFilter) ([]*Anomaly, error) {
	if s == nil || s.db == nil {
		return nil, errors.New("billingv2: store 未初始化")
	}
	where := " WHERE 1=1"
	args := []any{}
	if f.Status != "" {
		where += " AND status = ?"
		args = append(args, f.Status)
	}
	if f.Kind != "" {
		where += " AND kind = ?"
		args = append(args, f.Kind)
	}
	limit := f.Limit
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	args = append(args, limit)
	rows, err := s.db.Query(sqlAnomList+where+" ORDER BY id DESC LIMIT ?", args...)
	if err != nil {
		return nil, err
	}
	out := make([]*Anomaly, 0, len(rows))
	for _, r := range rows {
		out = append(out, anomalyFromRow(r))
	}
	return out, nil
}

// ListReconcileRuns 最近的 run 列表（降序）
func (s *Store) ListReconcileRuns(limit int) ([]*ReconcileRun, error) {
	if s == nil || s.db == nil {
		return nil, errors.New("billingv2: store 未初始化")
	}
	if limit <= 0 || limit > 100 {
		limit = 20
	}
	rows, err := s.db.Query(sqlRecListRuns, limit)
	if err != nil {
		return nil, err
	}
	out := make([]*ReconcileRun, 0, len(rows))
	for _, r := range rows {
		out = append(out, &ReconcileRun{
			ID: valInt(r, "id"), Kind: valStr(r, "kind"), Status: valStr(r, "status"),
			StartedAt: valInt(r, "started_at"), FinishedAt: valInt(r, "finished_at"),
			SummaryJSON: valStr(r, "summary_json"), AnomalyCount: valInt(r, "anomaly_count"),
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID > out[j].ID })
	return out, nil
}

// AnomalyCounts 按 kind 统计 open 异常数（后台摘要用）
func (s *Store) AnomalyCounts() (map[string]int, error) {
	if s == nil || s.db == nil {
		return nil, errors.New("billingv2: store 未初始化")
	}
	rows, err := s.db.Query("SELECT kind, COUNT(*) n FROM finance_anomalies WHERE status = 'open' GROUP BY kind")
	if err != nil {
		return nil, err
	}
	out := map[string]int{}
	for _, r := range rows {
		out[valStr(r, "kind")] = int(valInt(r, "n"))
	}
	return out, nil
}

// anyInt64 JSON 解出的数值（float64/int64/string）统一成 int64
func anyInt64(v any) int64 {
	switch x := v.(type) {
	case float64:
		return int64(x)
	case int64:
		return x
	case int:
		return int64(x)
	case string:
		return parseI64(x)
	}
	return 0
}
