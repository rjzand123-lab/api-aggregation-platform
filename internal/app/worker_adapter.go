package app

import (
	"aiapigo/internal/app/billingv2"
	"aiapigo/internal/mydb"
	"aiapigo/internal/worker"
	"context"
	"errors"
	"fmt"
	"time"
)

func (s *workerTasks) relay(ctx context.Context) (worker.Result, error) {
	n := s.app.RelayCronRun()
	var err error
	if n.CreditsFailed+n.CheckinFailed > 0 {
		err = errors.New("反代积分或签到失败")
	}
	return worker.Result{Summary: "反代账号", Count: int64(n.Accounts)}, err
}
func (s *workerTasks) coding(ctx context.Context) (worker.Result, error) {
	res, err := s.app.RunCodingRefUpdate()
	if err != nil {
		return worker.Result{}, err
	}
	return worker.Result{Summary: "更新模型", Count: int64(res.Changed)}, nil
}
func (s *workerTasks) holds(ctx context.Context) (worker.Result, error) {
	if !s.app.BillingV2Enabled() {
		return worker.Result{Summary: "账本 v2 未启用"}, nil
	}
	r, err := s.app.RecoverExpiredHoldsOnce(s.app.Now())
	if err == nil && r.Failed > 0 {
		err = errors.New("部分预扣未恢复")
	}
	return worker.Result{Summary: "扫描预扣", Count: int64(r.Scanned)}, err
}
func (s *workerTasks) reconcile(ctx context.Context) (worker.Result, error) {
	a := s.app
	if !a.BillingV2Enabled() {
		return worker.Result{Summary: "账本 v2 未启用"}, nil
	}
	day := a.Now().Format(time.DateOnly)
	if a.SettingGet(settingLastReconcileDay, "") == day {
		return worker.Result{Summary: "今日已完成"}, nil
	}
	r, err := a.BillingV2Store().Reconcile(billingv2.ReconcileKindDaily)
	if err != nil {
		return worker.Result{}, err
	}
	return worker.Result{Summary: fmt.Sprintf("对账 #%d 异常数", r.RunID), Count: int64(len(r.Anomalies)), Alert: len(r.Anomalies) > 0}, a.SettingPut(settingLastReconcileDay, day)
}
func (s *workerTasks) update(sql string) worker.Task {
	return func(ctx context.Context) (worker.Result, error) {
		n, _, err := s.app.DB.Exec(sql)
		return worker.Result{Summary: "更新行数", Count: n}, err
	}
}
func (s *workerTasks) count(msg, sql string, alert bool) worker.Task {
	return func(ctx context.Context) (worker.Result, error) {
		row, err := s.app.DB.QueryRow(sql)
		n := valIntRow(row, "n")
		return worker.Result{Summary: msg, Count: n, Alert: alert && n != 0}, err
	}
}

// Only rebuild completed time windows. Never overwrite usage_daily while Redis minute buckets are pending.
func (s *workerTasks) rollup(ctx context.Context) (worker.Result, error) {
	a := s.app
	if a.SettingInt(metricsRollupEnabledKey, 0) != 1 {
		return worker.Result{Summary: "指标聚合未启用"}, nil
	}
	a.rollupMetricsHourly(a.Now())
	return worker.Result{Summary: "小时指标已重算"}, ctx.Err()
}
func (s *workerTasks) verify(ctx context.Context) (worker.Result, error) {
	day := s.app.Now().AddDate(0, 0, -1).Format(time.DateOnly)
	row, err := s.app.DB.QueryRow(`SELECT (SELECT COUNT(*) FROM request_logs WHERE created_at>=? AND created_at<DATE_ADD(?,INTERVAL 1 DAY) AND status<>2) AS logs,
 (SELECT COALESCE(SUM(ok_n+fail_n),0) FROM usage_daily WHERE day=?) AS daily`, day, day, day)
	delta := valIntRow(row, "logs") - valIntRow(row, "daily")
	return worker.Result{Summary: day + " 请求数差异", Count: delta, Alert: delta != 0}, err
}

// The event flag and alert live in one InnoDB transaction. Retries cannot duplicate a delivered event.
func (s *workerTasks) alerts(ctx context.Context) (worker.Result, error) {
	var n int64
	err := s.app.DB.Tx(func(tx *mydb.Tx) error {
		rows, err := tx.Query("SELECT id,job_code,status FROM worker_runs WHERE alert_pending=1 ORDER BY id LIMIT 100 FOR UPDATE")
		if err != nil {
			return err
		}
		for _, row := range rows {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			id := valIntRow(row, "id")
			msg := fmt.Sprintf("任务 %s #%d %s", valStrRow(row, "job_code"), id, valStrRow(row, "status"))
			_, _, err = tx.Exec(`INSERT INTO alerts(rule_id,fingerprint,status,severity,summary,fired_at) VALUES(0,?,0,2,?,NOW())`, fmt.Sprintf("worker:%d", id), msg)
			if err != nil {
				return err
			}
			if _, _, err = tx.Exec("UPDATE worker_runs SET alert_pending=0 WHERE id=?", id); err != nil {
				return err
			}
			n++
		}
		return nil
	})
	return worker.Result{Summary: "已写入告警中心", Count: n}, err
}
