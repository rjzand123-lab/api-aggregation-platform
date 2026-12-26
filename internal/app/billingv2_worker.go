// 阶段 6 账本后台 Worker（Scheduler 巡检池每分钟一跳）：过期 hold 恢复 + 每日对账。
// 过期 hold 恢复：扫描「已过期的 active hold」（expires_at 与 lease_until 都过期，见 HoldExpired），查 request_logs 终态观测，
// 由 PlanRecovery/RecoverExpired 决策：有日志/用量 → Settle（含估算标记）；无日志也无用量 → Release；单笔失败不影响其余。
// 每日对账：每天跑一次 billingv2.Reconcile(kind=daily)（本地日期标记，失败保留标记让下次巡检重试——对账幂等）；
// 结果摘要写日志，异常落 finance_anomalies 待管理员处理。billing_v2=1 才运行，关闭时直接跳过。详见 ADR 0006 §6、§7。
package app

import (
	"errors"
	"log"
	"time"

	"aiapigo/internal/app/billingv2"
)

// settingLastReconcileDay 每日对账已执行日期（YYYY-MM-DD，本地时区）。
const settingLastReconcileDay = "billing_v2_reconcile_day"

// billingV2Recovery 适配 *Store 到 billingv2.RecoveryHolds（含过期 active
// hold 扫描 + request_logs 终态观测一次带出）。
type billingV2Recovery struct {
	app   *App
	store *billingv2.Store
}

func (r billingV2Recovery) Get(requestID string) (*billingv2.Hold, error) {
	return r.store.GetHold(requestID)
}

func (r billingV2Recovery) Settle(requestID string, actualU int64, detail map[string]any) error {
	_, err := r.store.Settle(requestID, actualU, billingv2.SettleDetail{
		RequestLogID: anyInt64Of(detail, "request_log_id"),
		Note:         strFromAny(detail, "note"),
	}, billingv2.PolicyFromEnforce(true))
	if errors.Is(err, billingv2.ErrDuplicateKey) {
		return nil
	}
	return err
}

func (r billingV2Recovery) Release(requestID, reason string) error {
	_, err := r.store.Release(requestID, reason)
	if errors.Is(err, billingv2.ErrDuplicateKey) {
		return nil
	}
	return err
}

// ListExpiredActive 扫描已过期 active hold（expires_at/lease_until 都过期），
// 并带出 request_logs 终态观测（一次查询，无 N+1）。
func (r billingV2Recovery) ListExpiredActive(now time.Time) ([]billingv2.HeldRecoveryCandidate, error) {
	rows, err := r.app.DB.Query(
		`SELECT id, request_id, account_id, amount_u, estimated_u, actual_u, has_actual, status,
		        created_at, updated_at, expires_at, lease_owner, lease_until, settle_entry_id
		 FROM holds
		 WHERE status = 'active'
		   AND (expires_at = 0 OR expires_at <= ?)
		   AND (lease_until = 0 OR lease_until <= ?)
		 ORDER BY id ASC LIMIT 200`, now.Unix(), now.Unix())
	if err != nil {
		return nil, err
	}
	out := make([]billingv2.HeldRecoveryCandidate, 0, len(rows))
	for _, row := range rows {
		h := &billingv2.Hold{
			ID: valIntRow(row, "id"), RequestID: valStrRow(row, "request_id"),
			AccountID: valIntRow(row, "account_id"), AmountU: valIntRow(row, "amount_u"),
			EstimatedU: valIntRow(row, "estimated_u"), ActualU: valIntRow(row, "actual_u"),
			HasActual: valIntRow(row, "has_actual") != 0, Status: valStrRow(row, "status"),
			CreatedAt: valIntRow(row, "created_at"), UpdatedAt: valIntRow(row, "updated_at"),
			ExpiresAt: valIntRow(row, "expires_at"), LeaseOwner: valStrRow(row, "lease_owner"),
			LeaseUntil: valIntRow(row, "lease_until"), SettleEntry: valIntRow(row, "settle_entry_id"),
		}
		c := billingv2.HeldRecoveryCandidate{Hold: h}
		if logs, lerr := r.requestLogOf(h); lerr == nil && logs != nil {
			c.Terminal = *logs
		}
		out = append(out, c)
	}
	return out, nil
}

// requestLogOf 取 hold 关联请求的终态观测（request_logs.request_id 或
// idempotency_key='settle:log:<id>' 对应；按 request_id 查最近一行）。
func (r billingV2Recovery) requestLogOf(h *billingv2.Hold) (*billingv2.TerminalObservation, error) {
	if h == nil || h.RequestID == "" {
		return nil, nil
	}
	row, err := r.app.DB.QueryRow(
		`SELECT id, success, prompt_tokens, completion_tokens, cached_tokens,
		        est_prompt_tokens, est_completion_tokens, price_snapshot_id, billing_status
		 FROM request_logs
		 WHERE request_id = ? OR idempotency_key = ?
		 ORDER BY id DESC LIMIT 1`, h.RequestID, "settle:"+h.RequestID)
	if err != nil {
		// 列缺失（旧库未迁移）或查不到：按无日志处理（走释放），不阻塞恢复
		return nil, nil
	}
	if row == nil {
		return nil, nil
	}
	obs := &billingv2.TerminalObservation{
		Found:   true,
		Success: valIntRow(row, "success") == 1,
		Usage: billingv2.Usage{
			Prompt:        valIntRow(row, "prompt_tokens"),
			Completion:    valIntRow(row, "completion_tokens"),
			Cached:        valIntRow(row, "cached_tokens"),
			HasUsage:      valIntRow(row, "prompt_tokens") > 0 || valIntRow(row, "completion_tokens") > 0,
			HasPrompt:     true,
			HasCompletion: true,
		},
		Estimate: billingv2.Estimate{
			Prompt:        valIntRow(row, "est_prompt_tokens"),
			HasPrompt:     valIntRow(row, "est_prompt_tokens") > 0,
			Completion:    valIntRow(row, "est_completion_tokens"),
			HasCompletion: valIntRow(row, "est_completion_tokens") > 0,
		},
	}
	// 价格快照缺失上报（对账用：结算按 0 记并保留标记）
	if valIntRow(row, "price_snapshot_id") == 0 {
		obs.PriceSnapshotMissing = true
	}
	return obs, nil
}

// RecoverExpiredHoldsOnce 恢复一轮过期 hold，返回统计（供日志/测试）。
func (a *App) RecoverExpiredHoldsOnce(now time.Time) (billingv2.RecoveryStats, error) {
	st := a.BillingV2Store()
	if st == nil {
		return billingv2.RecoveryStats{}, nil
	}
	stats, err := billingv2.RecoverExpired(billingV2Recovery{app: a, store: st}, now)
	if stats.Scanned > 0 {
		log.Printf("[billingv2] 过期 hold 恢复：扫描 %d，结算 %d，释放 %d，失败 %d",
			stats.Scanned, stats.Settled, stats.Released, stats.Failed)
	}
	return stats, err
}

// maybeBillingV2Worker Scheduler 巡检池任务：每分钟调一次；只有 v2 开启时动作。
func (s *Scheduler) maybeBillingV2Worker() {
	if s == nil || s.app == nil || !s.app.BillingV2Enabled() {
		return
	}
	// ① 过期 hold 恢复（轻量：一条索引扫描）
	if _, err := s.app.RecoverExpiredHoldsOnce(s.app.Now()); err != nil {
		log.Printf("[billingv2] 过期 hold 恢复失败: %v", err)
	}
	// ② 每日对账（一天一次；失败不写标记，下次巡检重试）
	day := s.app.Now().Format("2006-01-02")
	if s.app.SettingGet(settingLastReconcileDay, "") == day {
		return
	}
	st := s.app.BillingV2Store()
	if st == nil {
		return
	}
	res, err := st.Reconcile(billingv2.ReconcileKindDaily)
	if err != nil {
		log.Printf("[billingv2] 每日对账失败: %v", err)
		return
	}
	if err := s.app.SettingPut(settingLastReconcileDay, day); err != nil {
		log.Printf("[billingv2] 写对账日期标记失败: %v", err)
	}
	if len(res.Anomalies) > 0 {
		log.Printf("[billingv2] 每日对账 run=%d 检出 %d 条异常（详见 finance_anomalies）", res.RunID, len(res.Anomalies))
	} else {
		log.Printf("[billingv2] 每日对账 run=%d 通过", res.RunID)
	}
}

// 值读取小工具（行 map）
func valIntRow(row map[string]any, key string) int64 {
	v, ok := row[key]
	if !ok || v == nil {
		return 0
	}
	switch x := v.(type) {
	case int64:
		return x
	case int:
		return int64(x)
	case uint64:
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

func valStrRow(row map[string]any, key string) string {
	v, ok := row[key]
	if !ok || v == nil {
		return ""
	}
	switch x := v.(type) {
	case string:
		return x
	case []byte:
		return string(x)
	}
	return ""
}

func anyInt64Of(m map[string]any, key string) int64 {
	if m == nil {
		return 0
	}
	return valIntRow(m, key)
}

func strFromAny(m map[string]any, key string) string {
	if m == nil {
		return ""
	}
	return valStrRow(m, key)
}
