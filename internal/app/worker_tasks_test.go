package app

import (
	"aiapigo/internal/settings"
	"aiapigo/internal/worker"
	"context"
	"sync/atomic"
	"testing"
	"time"
)

// Start two real loops against the persistent retry left by TestWorkerDB.
func testWorkerRestart(t *testing.T, db, peer workerDB, one worker.Registry, id int64) {
	t.Helper()
	var calls atomic.Int32
	executed := make(chan struct{}, 2)
	job := one["cache_refresh"]
	job.Execute = func(context.Context) (worker.Result, error) {
		calls.Add(1)
		executed <- struct{}{}
		return worker.Result{Summary: "test"}, nil
	}
	one[job.Code] = job
	var runners []*worker.Runner
	for _, store := range []workerDB{db, peer} {
		r, err := worker.Start(store, one, 2)
		if err != nil {
			t.Fatal(err)
		}
		runners = append(runners, r)
	}
	select {
	case <-executed:
	case <-time.After(5 * time.Second):
		t.Error("retry lost after restart")
	}
	for _, r := range runners {
		if err := r.Stop(t.Context()); err != nil {
			t.Error(err)
		}
	}
	detail, err := db.WorkerDetail(id)
	if err != nil || calls.Load() != 1 || detail["status"] != "succeeded" {
		t.Fatal("restart", calls.Load(), detail, err)
	}
}

func testWorkerBoundaries(t *testing.T, a *App, jobs worker.Registry) {
	t.Helper()
	for _, sql := range []string{
		"CREATE TABLE providers(id int,status int)",
		"INSERT INTO providers VALUES(1,1),(2,1),(3,0)",
		"CREATE TABLE api_sources(provider_id int,status int,cooldown_until datetime,cooldown_reason varchar(64))",
		"INSERT INTO api_sources VALUES(1,1,NOW(),'test'),(2,1,NOW()+INTERVAL 1 HOUR,'test')",
		"CREATE TABLE token_plan_purchases(status varchar(16),expires_at datetime,quota_tokens_reserved bigint)",
		"INSERT INTO token_plan_purchases VALUES ('active',NOW(),0),('active',NULL,0),('active',NOW(),7),('refunded',NOW(),0)",
		"CREATE TABLE user_extra_grant_batches(enabled int,expire_at datetime)",
		"INSERT INTO user_extra_grant_batches VALUES (1,NOW()),(1,NULL),(1,NOW()+INTERVAL 1 DAY)",
		"CREATE TABLE request_logs(created_at datetime,status int)",
		"INSERT INTO request_logs VALUES (NOW()-INTERVAL 1 DAY,1),(NOW()-INTERVAL 1 DAY,2)",
		"CREATE TABLE usage_daily(day date,ok_n int,fail_n int)",
		"INSERT INTO usage_daily VALUES (CURDATE()-INTERVAL 1 DAY,1,0)",
	} {
		if _, _, err := a.DB.Exec(sql); err != nil {
			t.Fatal(err)
		}
	}
	for _, key := range []string{"plan_expire", "grant_expire", "account_cooldown_recover"} {
		for _, want := range []int64{1, 0} {
			r, err := jobs[key].Execute(t.Context())
			if err != nil || r.Count != want {
				t.Fatal(key, r, err)
			}
		}
	}
	if v, e := jobs["provider_status"].Execute(t.Context()); e != nil || v.Count != 1 {
		t.Fatal(v, e)
	}
	a.loc = time.Local
	for _, want := range []bool{false, true} {
		r, err := jobs["stats_verify"].Execute(t.Context())
		if err != nil || r.Alert != want {
			t.Fatal(r, err)
		}
		if _, _, err = a.DB.Exec("UPDATE usage_daily SET ok_n=0"); err != nil {
			t.Fatal(err)
		}
	}
	values, err := a.SettingSnapshot(settings.All())
	if err != nil || values["worker_drain_timeout"] != "23" || values["pay_api_key"] != "***" {
		t.Fatal("settings", err)
	}
}
