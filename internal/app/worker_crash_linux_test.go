package app

import (
	"aiapigo/internal/worker"
	"context"
	"os"
	"testing"
	"time"
)

func TestLinuxLeaseCrash(t *testing.T) {
	if os.Getenv("WORKER_CLAIM_FILE") == "" || os.Getenv("MYSQL_DB") != "kill_worker_test" {
		t.Skip("only in disposable Linux crash suite")
	}
	a := newDeliverTestApp(t)
	for _, sql := range workerTables {
		if _, _, err := a.DB.Exec(sql); err != nil {
			t.Fatal(err)
		}
	}
	jobs := worker.Registry{}
	jobs.Register(worker.Job{Code: "kill_test", Name: "Linux SIGKILL", Group: "system", Schedule: "@every 1h", Timeout: 5, Execute: func(ctx context.Context) (worker.Result, error) {
		if os.Getenv("CRASH") == "1" {
			if err := os.WriteFile(os.Getenv("WORKER_CLAIM_FILE"), []byte("ok"), 0600); err != nil {
				return worker.Result{}, err
			}
			select {}
		}
		return worker.Result{Summary: "success"}, nil
	}})
	r, err := worker.Start(workerDB{a}, jobs, 2)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Stop(context.Background())
	for i := 0; i < 80; i++ {
		row, err := a.DB.QueryRow("SELECT COUNT(*) n FROM worker_runs WHERE status='succeeded' AND attempt=2 AND reclaim_count=1")
		if err != nil {
			t.Fatal(err)
		}
		if intOf(row, "n") == 1 {
			return
		}
		time.Sleep(time.Second)
	}
	t.Fatal("no recovery after 80s")
}
