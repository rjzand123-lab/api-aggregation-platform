package app

import (
	"aiapigo/internal/worker"
	"context"
	"time"
)

// workerTasks binds the existing maintenance operations. No independent timers or local locks.
type workerTasks struct{ app *App }

func (a *App) StartWorker() (*worker.Runner, error) {
	a.BillingV2Store() // initialize before concurrent recovery and reconciliation
	return worker.Start(workerDB{a}, a.workerJobs(), min(64, max(2, a.SettingInt("worker_max_parallel", 8))))
}
func (a *App) WorkerDrainTimeout() time.Duration {
	return time.Duration(min(120, max(1, a.SettingInt("worker_drain_timeout", 15)))) * time.Second
}

func maintenance(fn func()) worker.Task {
	return func(ctx context.Context) (worker.Result, error) {
		if ctx.Err() != nil {
			return worker.Result{}, ctx.Err()
		}
		fn()
		return worker.Result{Summary: "巡检结束"}, ctx.Err()
	}
}
func checkedTask(fn func() error) worker.Task {
	return func(ctx context.Context) (worker.Result, error) {
		if ctx.Err() != nil {
			return worker.Result{}, ctx.Err()
		}
		return worker.Result{}, fn()
	}
}

func (a *App) workerJobs() worker.Registry {
	s := &workerTasks{a}
	jobs := worker.Registry{}
	add := func(code, name, group, sched string, timeout int, fn worker.Task) {
		j := worker.Job{Code: code, Name: name, Group: group, Schedule: sched, Timeout: timeout, Location: a.locOrUTC(), Execute: fn}
		if code == "coding_ref_fetch" || code == "reconcile_billing" || code == "quota_reset" {
			j.Dedupe = "day"
		}
		jobs.Register(j)
	}
	const minute = "@every 60s"
	add("pay_expire", "查单与关单", "orders", "@every 30s", 30, maintenance(s.maybePayExpire))
	add("deliver_recover", "中断发货恢复", "orders", "@every 30s", 60, maintenance(s.maybeDeliverRecover))
	add("purge_pay_orders", "清理未支付订单", "orders", "@every 30s", 120, checkedTask(s.maybePurgePayOrders))
	add("retry_content_invalidate", "内容缓存补删", "system", minute, 30, maintenance(s.maybeRetryContentInvalidate))
	add("flush_usage", "分钟用量落库", "stats", minute, 60, maintenance(s.maybeFlushUsage))
	add("part_exhaust_sync", "额度判定同步", "billing", minute, 60, maintenance(func() { a.syncPartExhaustPolicy(); a.flushPartExhaustDivergence() }))
	add("purge_rate_counters", "限流计数清理", "cleanup", minute, 60, maintenance(s.maybePurgeRateCounters))
	add("sweep_pending_logs", "清理超时请求", "cleanup", minute, 60, maintenance(func() { a.SweepStalePendingLogs() }))
	add("purge_expired_logs", "过期日志清理", "cleanup", "@every 1h", 1800, maintenance(s.maybePurgeExpiredLogs))
	add("purge_moderation", "违规证据清理", "cleanup", "@every 1h", 1800, maintenance(s.maybePurgeModeration))
	add("mihomo_keepalive", "代理保活", "system", minute, 30, maintenance(s.maybeMihomo))
	add("relay_account_cron", "反代积分与签到", "health", minute, 300, s.relay)
	add("workbuddy_refresh", "WorkBuddy 刷新", "health", minute, 120, maintenance(s.maybeRefreshWorkBuddy))
	add("coding_ref_fetch", "模型目录更新", "system", "@every 1h", 300, s.coding)
	add("health_check", "渠道与账号健康检查", "health", minute, 600, func(ctx context.Context) (worker.Result, error) {
		n, err := a.runHealthChecks(ctx)
		return worker.Result{Summary: "检查项", Count: int64(n)}, err
	})
	add("probe_fields", "字段能力补探", "health", minute, 120, maintenance(s.maybeProbeFields))
	add("probe_input_budget", "输入预算探测", "health", minute, 300, maintenance(s.maybeProbeInputBudget))
	add("calibrate_ratio", "Token 系数校准", "stats", minute, 60, maintenance(s.maybeCalibrateRatio))
	add("free_daily", "免费日额度补发", "billing", minute, 60, maintenance(s.maybeFreeDaily))
	add("billing_v2_worker", "恢复过期预扣", "billing", minute, 120, s.holds)
	add("metrics_rollup", "指标聚合", "stats", minute, 180, maintenance(s.maybeMetricsRollup))
	var acc concurrencyMinuteAccumulator
	add("metrics_sample", "并发采样", "stats", "@every "+metricsConcurrencySampleInterval.String(), 10, checkedTask(func() error {
		if a.SettingInt(metricsRollupEnabledKey, 0) != 1 {
			return nil
		}
		acc.Observe(a.Now(), ConcurrencySnapshot())
		return a.writeConcurrencySample(&acc)
	}))
	add("log_archive", "日志归档", "cleanup", minute, 1800, checkedTask(s.maybeArchiveLogs))
	add("alert_eval", "告警规则评估", "alert", minute, 60, maintenance(s.maybeAlertEval))
	add("alert_dispatch", "任务异常告警", "alert", "@every 30s", 30, s.alerts)
	add("reconcile_billing", "每日对账", "billing", "10 3 * * *", 900, s.reconcile)
	add("plan_expire", "套餐过期", "billing", "@every 5m", 60, s.update("UPDATE token_plan_purchases SET status='expired' WHERE status='active' AND quota_tokens_reserved=0 AND expires_at<=NOW()"))
	add("grant_expire", "额度包过期", "billing", "@every 5m", 60, s.update("UPDATE user_extra_grant_batches SET enabled=0 WHERE enabled=1 AND expire_at IS NOT NULL AND expire_at<=NOW()"))
	add("quota_reset", "跨日发放免费额度", "billing", "0 0 * * *", 300, maintenance(s.maybeFreeDaily))
	add("account_cooldown_recover", "清除已到期的渠道冷却", "health", minute, 60, s.update("UPDATE api_sources SET cooldown_until=NULL,cooldown_reason='' WHERE cooldown_until<=NOW()"))
	add("provider_status", "供应商启用状态", "health", "@every 5m", 60, s.count("没有可用渠道的启用供应商", "SELECT COUNT(*) n FROM providers p WHERE p.status=1 AND NOT EXISTS (SELECT 1 FROM api_sources c WHERE c.provider_id=p.id AND c.status=1 AND (c.cooldown_until IS NULL OR c.cooldown_until<=NOW()))", false))
	add("model_capability_refresh", "模型能力索引修复", "health", "@every 6h", 300, maintenance(func() { a.AbilitiesSelfHeal() }))
	add("stats_rollup", "小时用量聚合", "stats", "0 * * * *", 300, s.rollup)
	add("stats_verify", "核对昨日请求汇总", "stats", "30 2 * * *", 300, s.verify)
	add("data_integrity_check", "核查异常套餐关联", "system", "10 4 * * *", 300, s.count("无关联用户的有效套餐", `SELECT COUNT(*) n FROM token_plan_purchases p LEFT JOIN users u ON u.id=p.user_id WHERE u.id IS NULL AND p.status='active'`, true))
	add("cache_refresh", "预热模型元数据", "system", "@every 5m", 60, maintenance(func() { a.ModelMetaAll() }))
	add("config_sync", "刷新配置版本", "system", minute, 30, checkedTask(a.syncSettingsVersion))
	add("plugin_export", "插件导出", "system", "@every 30s", 45, s.sendExport)
	add("plugin_alerts", "发送插件告警", "alert", "@every 30s", 120, s.pluginAlerts)
	add("plugin_cleanup", "清理插件调用日志", "cleanup", "15 4 * * *", 120, s.update("DELETE FROM plugin_calls WHERE created_at < NOW()-INTERVAL 30 DAY LIMIT 10000"))
	return jobs
}
