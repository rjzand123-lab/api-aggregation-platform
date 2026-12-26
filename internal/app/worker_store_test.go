package app

import (
	"aiapigo/internal/worker"
	"fmt"
	"os"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestWorkerRegistration(t *testing.T) {
	a := newTestApp(nil)
	jobs := a.workerJobs()
	for _, code := range strings.Fields("pay_expire deliver_recover purge_pay_orders retry_content_invalidate flush_usage part_exhaust_sync purge_rate_counters sweep_pending_logs purge_expired_logs purge_moderation mihomo_keepalive relay_account_cron workbuddy_refresh coding_ref_fetch health_check probe_fields probe_input_budget calibrate_ratio free_daily billing_v2_worker metrics_rollup log_archive alert_eval reconcile_billing alert_dispatch stats_verify") {
		if jobs[code].Execute == nil {
			t.Error(code)
		}
	}
	for _, sql := range workerTables {
		if tableNameOfCreate(sql) == "" {
			t.Fatal("migration would be skipped")
		}
	}
	for _, values := range []map[string]int{{"enabled": 2}, {"timeout_sec": 31}, {"max_attempts": 4}, {"concurrency": 2}, {"schedule": 1}} {
		if a.WorkerSave("pay_expire", values) != ErrWorkerPolicy {
			t.Error(values)
		}
	}
	if v, ok := a.SettingGetSpec("pay_api_key"); !ok || v != "***" {
		t.Fatal("secret")
	}
	if a.SettingSetSpec("unknown", "value") == nil || a.SettingSetSpec("pay_api_key", "value") == nil {
		t.Fatal("unsafe key")
	}
}

// Only run on a fresh disposable *_worker_test database. Never reuse the site database.
func TestWorkerDB(t *testing.T) {
	if !strings.HasSuffix(os.Getenv("MYSQL_DB"), "_worker_test") {
		t.Skip("requires isolated *_worker_test database")
	}
	a := newDeliverTestApp(t)
	b := newDeliverTestApp(t)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	exec := func(q string, args ...any) { t.Helper(); _, _, err := a.DB.Exec(q, args...); must(err) }
	count := func(q string, want int) {
		t.Helper()
		row, err := a.DB.QueryRow(q)
		must(err)
		if intOf(row, "n") != want {
			t.Fatal(q, row)
		}
	}
	count("SELECT COUNT(*) n FROM information_schema.tables WHERE table_schema=DATABASE()", 0)
	for range 2 {
		for _, ddl := range workerTables {
			exec(ddl)
		}
	}
	for _, ddl := range append(schemaMigrationObservabilityTables, schemaMigrationRiskTables...) {
		switch tableNameOfCreate(ddl) {
		case "alerts", "admin_audit_logs":
			exec(ddl)
		}
	}
	exec("CREATE TABLE settings(skey varchar(191) PRIMARY KEY,svalue text) ENGINE=InnoDB")
	db, peer := workerDB{a}, workerDB{b}
	jobs := a.workerJobs()
	one := worker.Registry{"cache_refresh": jobs["cache_refresh"]}
	must(db.SyncJobs(one))
	must(peer.SyncJobs(one))
	var wg sync.WaitGroup
	results := make(chan *worker.Run, 2)
	for _, store := range []workerDB{db, peer} {
		wg.Go(func() {
			if err := store.Schedule(one); err != nil {
				t.Error(err)
			}
			r, err := store.Claim(one, false)
			if err != nil {
				t.Error(err)
			}
			results <- r
		})
	}
	wg.Wait()
	close(results)
	var run *worker.Run
	for r := range results {
		if r != nil {
			if run != nil {
				t.Fatal("double claim")
			}
			run = r
		}
	}
	if run == nil {
		t.Fatal("not claimed")
	}
	count("SELECT COUNT(*) n FROM worker_runs", 1)
	ok, err := db.Renew(*run)
	must(err)
	if !ok {
		t.Fatal("renew")
	}
	stale := *run
	must(db.Release(*run))
	run, err = peer.Claim(one, false)
	must(err)
	if run == nil || run.Attempt != 1 {
		t.Fatal("restart")
	}
	if db.Finish(stale, worker.Outcome{Status: "succeeded"}) == nil {
		t.Fatal("stale lease accepted")
	}
	must(db.Finish(*run, worker.Outcome{Status: "pending", ErrorCode: "test", Message: "failure"}))
	for attempt := 2; attempt <= 3; attempt++ {
		run, err = peer.Claim(one, false)
		must(err)
		if run == nil || run.Attempt != attempt {
			t.Fatal("retry", attempt)
		}
		exec("UPDATE worker_runs SET lease_until=NOW()-INTERVAL 1 MINUTE WHERE id=?", run.ID)
		must(db.Reap())
	}
	count("SELECT COUNT(*) n FROM worker_runs WHERE status='dead' AND reclaim_count=2 AND alert_pending=1", 1)
	for range 2 {
		_, err = jobs["alert_dispatch"].Execute(t.Context())
		must(err)
	}
	count("SELECT COUNT(*) n FROM alerts", 1)
	must(a.WorkerSave("cache_refresh", map[string]int{"enabled": 0, "timeout_sec": 15}))
	must(db.SyncJobs(one))
	count("SELECT COUNT(*) n FROM worker_jobs WHERE enabled=0 AND timeout_sec=15", 1)
	id, err := a.WorkerManual("", run.ID, "manual-request", 11)
	must(err)
	if _, err = b.WorkerManual("cache_refresh", 0, "other", 12); err != ErrWorkerBusy {
		t.Fatal("concurrent manual run", err)
	}
	row, err := a.WorkerDetail(id)
	must(err)
	if valIntRow(row, "retry_of") != run.ID || intOf(row, "admin_id") != 11 {
		t.Fatal(row)
	}
	count("SELECT COUNT(*) n FROM worker_attempts", 3)
	_, err = a.WorkerList("", false)
	must(err)
	_, err = a.WorkerRuns("cache_refresh", "dead", "", "", 10, 0)
	must(err)
	must(a.SettingSetSpec("worker_drain_timeout", "23"))
	must(b.syncSettingsVersion())
	if b.WorkerDrainTimeout() != 23*time.Second {
		t.Fatal("version")
	}
	must(a.WriteAdminAuditSync(AdminAuditEntry{Route: "worker_run_retry", AdminID: 11, Detail: fmt.Sprintf(`{"id":%d,"password":"private"}`, id)}))
	count("SELECT COUNT(*) n FROM admin_audit_logs WHERE detail NOT LIKE '%private%'", 1)
	a.Cfg.RuntimeDir = t.TempDir()
	must(a.spoolAudit([]AdminAuditEntry{a.cleanAdminAudit(AdminAuditEntry{Route: "spool_test", AdminID: 402})}))
	a.replayAudit()
	a.replayAudit()
	count("SELECT count(*) n FROM admin_audit_logs WHERE admin_id=402", 1)
	testWorkerRestart(t, db, peer, one, id)
	testWorkerBoundaries(t, a, jobs)
	must(db.SyncJobs(jobs))
	count("SELECT COUNT(*) n FROM worker_jobs", len(jobs))
}
