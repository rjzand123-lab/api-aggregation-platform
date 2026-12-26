package worker

import (
	"context"
	"errors"
	"log"
	"sync"
	"sync/atomic"
	"time"
)

type Run struct {
	ID             int64
	Owner          string
	Job            Job
	Attempt, Limit int
}
type Outcome struct {
	Status, ErrorCode, Message string
	Result                     Result
	Delay                      int
	Duration                   int64
}
type Store interface {
	SyncJobs(Registry) error
	Schedule(Registry) error
	Claim(Registry, bool) (*Run, error)
	Renew(Run) (bool, error)
	Finish(Run, Outcome) error
	Release(Run) error
	Reap() error
}

type Runner struct {
	last       atomic.Int64
	db         Store
	jobs       Registry
	stop, done chan struct{}
	once       sync.Once
	cancel     context.CancelFunc
}

func Start(db Store, jobs Registry, parallel int) (*Runner, error) {
	if err := db.SyncJobs(jobs); err != nil {
		return nil, err
	}
	ctx, cancel := context.WithCancel(context.Background())
	r := &Runner{db: db, jobs: jobs, stop: make(chan struct{}), done: make(chan struct{}), cancel: cancel}
	go r.loop(ctx, max(2, parallel))
	return r, nil
}
func (r *Runner) Stop(ctx context.Context) error {
	r.once.Do(func() { close(r.stop) })
	select {
	case <-r.done:
		return nil
	case <-ctx.Done():
		r.cancel()
		// Cooperative tasks release their leases. Never release a still executing legacy call.
		select {
		case <-r.done:
		case <-time.After(time.Second):
		}
		return ctx.Err()
	}
}

func (r *Runner) loop(ctx context.Context, n int) {
	defer close(r.done)
	defer r.cancel()
	var wg sync.WaitGroup
	defer wg.Wait()
	orders, other := make(chan struct{}, 1), make(chan struct{}, n-1)
	tick := time.NewTicker(2 * time.Second)
	defer tick.Stop()
	for {
		if err := r.db.Reap(); err != nil {
			log.Printf("worker reap: %v", err)
		}
		if err := r.db.Schedule(r.jobs); err != nil {
			log.Printf("worker schedule: %v", err)
		} else {
			r.last.Store(time.Now().Unix())
		}
		for _, slots := range []chan struct{}{orders, other} {
			for len(slots) < cap(slots) {
				select {
				case <-r.stop:
					return
				default:
				}
				run, err := r.db.Claim(r.jobs, slots == orders)
				if err != nil {
					log.Printf("worker claim: %v", err)
					break
				}
				if run == nil {
					break
				}
				select {
				case <-r.stop:
					if err := r.db.Release(*run); err != nil {
						log.Printf("worker release %d: %v", run.ID, err)
					}
					return
				default:
				}
				slots <- struct{}{}
				wg.Go(func() { defer func() { <-slots }(); r.execute(ctx, *run) })
			}
		}
		select {
		case <-r.stop:
			return
		case <-tick.C:
		}
	}
}

func invoke(ctx context.Context, fn Task) (result Result, err error) {
	defer func() {
		if recover() != nil {
			err = errPanic
		}
	}()
	return fn(ctx)
}

var errPanic = errors.New("worker panic")

func (r *Runner) execute(parent context.Context, run Run) {
	started := time.Now()
	timeout := time.Duration(run.Job.Timeout) * time.Second
	ctx, cancel := context.WithTimeout(parent, timeout)
	defer cancel()
	// Keep ownership until the callback actually returns, including legacy blocking calls.
	stop, done := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(done)
		tick := time.NewTicker(max(time.Second, timeout/3))
		defer tick.Stop()
		for {
			select {
			case <-stop:
				return
			case <-parent.Done():
				return
			case <-tick.C:
				ok, err := r.db.Renew(run)
				if err != nil || !ok {
					cancel()
					return
				}
			}
		}
	}()
	result, err := invoke(ctx, run.Job.Execute)
	close(stop)
	<-done
	if parent.Err() != nil {
		if e := r.db.Release(run); e != nil {
			log.Printf("worker release %d: %v", run.ID, e)
		}
		return
	}
	o := Outcome{Status: "succeeded", Duration: time.Since(started).Milliseconds(), Result: result}
	if ctx.Err() != nil {
		err = ctx.Err()
	}
	if err != nil {
		o.ErrorCode = "task_error"
		if errors.Is(err, errPanic) {
			o.ErrorCode = "panic"
		}
		if errors.Is(err, context.DeadlineExceeded) {
			o.ErrorCode = "timeout"
		}
		if errors.Is(err, context.Canceled) {
			o.ErrorCode = "lease_lost"
		}
		o.Message = err.Error()
		o.Status = "dead"
		if run.Attempt < run.Limit {
			o.Status = "pending"
			o.Delay = run.Job.Delay(run.Attempt)
		}
	}
	if err := r.db.Finish(run, o); err != nil {
		log.Printf("worker finish %d: %v", run.ID, err)
	}
}

func (r *Runner) Alive() bool { return time.Now().Unix()-r.last.Load() < 10 }
