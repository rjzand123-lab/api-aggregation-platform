package worker

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestRegistrationAndTime(t *testing.T) {
	local := time.FixedZone("CST", 8*3600)
	now := time.Date(2026, 12, 26, 15, 59, 59, 0, time.UTC)
	j := Job{Code: "work", Schedule: "0 0 * * *", Location: local, Dedupe: "day", Execute: func(context.Context) (Result, error) { return Result{}, nil }}
	r := Registry{}
	r.Register(j)
	next, err := j.Next(now)
	if err != nil || next.Sub(now) != time.Second || j.Key(next) != "work:day:2026-12-27" {
		t.Fatal(next, err)
	}
	j = r["work"]
	if j.MaxAttempts != 3 || j.Concurrency != 1 || j.Overlap != "skip" {
		t.Fatal("defaults")
	}
	for _, bad := range []string{"@every -1m", "@every 500ms", "60 1 * * *", "1 24 * * *"} {
		j.Schedule = bad
		if _, err := j.Next(now); err == nil {
			t.Error(bad)
		}
	}
	j.Schedule = "@every 30s"
	if n, e := j.Next(now); e != nil || n.Sub(now) != 30*time.Second {
		t.Fatal(n, e)
	}
	for range 100 {
		for i, base := range []int{30, 60, 120, 240, 480, 960, 1800} {
			if d := j.Delay(i + 1); d < base*8/10 || d > min(1800, base*12/10) {
				t.Fatal(i, d)
			}
		}
	}
	defer func() {
		if recover() == nil {
			t.Fatal("accepted duplicate")
		}
	}()
	r.Register(j)
}

type probeStore struct {
	Store
	finish   Outcome
	released bool
}

func (p *probeStore) Release(Run) error             { p.released = true; return nil }
func (p *probeStore) Finish(_ Run, o Outcome) error { p.finish = o; return nil }
func (p *probeStore) Renew(Run) (bool, error)       { return true, nil }
func TestExecution(t *testing.T) {
	p := &probeStore{}
	runner := Runner{db: p}
	r := Run{Attempt: 1, Limit: 2, Job: Job{Timeout: 1, Backoff: 30, MaxBackoff: 1800}}
	r.Job.Execute = func(context.Context) (Result, error) { panic("secret") }
	runner.execute(t.Context(), r)
	if p.finish.Status != "pending" || p.finish.ErrorCode != "panic" || p.finish.Message != "worker panic" {
		t.Fatal(p.finish)
	}
	r.Attempt = 2
	r.Job.Execute = func(context.Context) (Result, error) { return Result{}, errors.New("fail") }
	runner.execute(t.Context(), r)
	if p.finish.Status != "dead" {
		t.Fatal(p.finish)
	}
	r.Job.Execute = func(ctx context.Context) (Result, error) { <-ctx.Done(); return Result{}, ctx.Err() }
	runner.execute(t.Context(), r)
	if p.finish.ErrorCode != "timeout" {
		t.Fatal(p.finish)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	runner.execute(ctx, r)
	if !p.released {
		t.Fatal("not released")
	}
}
