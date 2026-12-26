package app

import (
	"aiapigo/internal/mydb"
	"aiapigo/internal/worker"
	"crypto/rand"
	"errors"
	"sort"
	"time"
)

type workerDB struct{ *App }

func (s workerDB) SyncJobs(jobs worker.Registry) error {
	row, err := s.DB.QueryRow("SELECT UNIX_TIMESTAMP() AS ts")
	if err != nil {
		return err
	}
	now := time.Unix(valIntRow(row, "ts"), 0)
	codes := make([]string, 0, len(jobs))
	for k := range jobs {
		codes = append(codes, k)
	}
	sort.Strings(codes)
	for _, code := range codes {
		j := jobs[code]
		var next any
		if j.Schedule != "" {
			t := now
			if j.Schedule[0] != '@' {
				t, err = j.Next(now)
				if err != nil {
					return err
				}
			}
			next = t.Unix()
		}
		_, _, err = s.DB.Exec(`INSERT INTO worker_jobs
 (code,name,group_name,schedule,timezone,timeout_sec,max_attempts,backoff_sec,max_backoff_sec,
 concurrency,dedupe_mode,overlap_policy,next_run_at) VALUES (?,?,?,?,?,?,?,?,?,?,?,?,FROM_UNIXTIME(?))
 ON DUPLICATE KEY UPDATE name=VALUES(name),group_name=VALUES(group_name),
 next_run_at=IF(schedule<>VALUES(schedule),VALUES(next_run_at),COALESCE(next_run_at,VALUES(next_run_at))),
 schedule=VALUES(schedule),timezone=VALUES(timezone),dedupe_mode=VALUES(dedupe_mode),
 overlap_policy=VALUES(overlap_policy),backoff_sec=VALUES(backoff_sec),max_backoff_sec=VALUES(max_backoff_sec)`,
			j.Code, j.Name, j.Group, j.Schedule, j.Location.String(), j.Timeout, j.MaxAttempts, j.Backoff, j.MaxBackoff, j.Concurrency, j.Dedupe, j.Overlap, next)
		if err != nil {
			return err
		}
	}
	return nil
}
func (s workerDB) Schedule(jobs worker.Registry) error {
	rows, err := s.DB.Query("SELECT code FROM worker_jobs WHERE enabled=1 AND next_run_at<=NOW() ORDER BY next_run_at,code")
	if err != nil {
		return err
	}
	var first error
	for _, row := range rows {
		if j, ok := jobs[valStrRow(row, "code")]; ok && j.Schedule != "" {
			if e := s.enqueueSlot(j); e != nil && first == nil {
				first = e
			}
		}
	}
	return first
}

func lockJob(tx *mydb.Tx, code string) (map[string]any, error) {
	return tx.QueryRow(`SELECT *,UNIX_TIMESTAMP(next_run_at) AS slot_ts,UNIX_TIMESTAMP() AS now_ts
 FROM worker_jobs WHERE code=? FOR UPDATE`, code)
}

func busy(tx *mydb.Tx, code string) (bool, error) {
	_, err := tx.QueryRow("SELECT id FROM worker_runs WHERE job_code=? AND status IN ('pending','running') LIMIT 1", code)
	if err == mydb.ErrNoRows {
		return false, nil
	}
	return err == nil, err
}

func (s workerDB) enqueueSlot(j worker.Job) error {
	return s.DB.Tx(func(tx *mydb.Tx) error {
		row, err := lockJob(tx, j.Code)
		if err != nil {
			return err
		}
		slot, now := valIntRow(row, "slot_ts"), valIntRow(row, "now_ts")
		if intOf(row, "enabled") != 1 || slot == 0 || slot > now {
			return nil
		}
		next, err := j.Next(time.Unix(now, 0))
		if err != nil {
			return err
		}
		_, _, err = tx.Exec("UPDATE worker_jobs SET next_run_at=FROM_UNIXTIME(?) WHERE code=?", next.Unix(), j.Code)
		if err != nil {
			return err
		}
		if j.Overlap == "skip" {
			active, err := busy(tx, j.Code)
			if err != nil || active {
				return err
			}
		}
		keyTime := slot
		if j.Dedupe == "day" {
			keyTime = now
		} // A delayed daily task belongs to the local day it actually runs.
		key := j.Key(time.Unix(keyTime, 0))
		_, err = tx.QueryRow("SELECT id FROM worker_runs WHERE job_code=? AND dedupe_key=?", j.Code, key)
		if err == nil {
			return nil
		}
		if err != mydb.ErrNoRows {
			return err
		}
		_, _, err = tx.Exec(`INSERT INTO worker_runs(job_code,dedupe_key,trigger_type,max_attempts,scheduled_at)
 VALUES(?,?,'schedule',?,FROM_UNIXTIME(?))`, j.Code, key, row["max_attempts"], slot)
		if err != nil {
			return err
		}
		_, _, err = tx.Exec("UPDATE worker_jobs SET last_run_at=NOW() WHERE code=?", j.Code)
		return err
	})
}

var ErrWorkerBusy = errors.New("该任务已有未完成的执行")
var ErrWorkerRetry = errors.New("只能重跑失败或死信记录")

func (a *App) WorkerManual(code string, retry int64, request string, admin int) (int64, error) {
	var id int64
	kind := "manual"
	if retry > 0 {
		row, err := a.DB.QueryRow("SELECT job_code FROM worker_runs WHERE id=?", retry)
		if err != nil {
			return 0, err
		}
		code = valStrRow(row, "job_code")
		kind = "retry"
	}
	if _, ok := a.workerJobs()[code]; !ok {
		return 0, mydb.ErrNoRows
	}
	err := a.DB.Tx(func(tx *mydb.Tx) error {
		row, err := lockJob(tx, code)
		if err != nil {
			return err
		}
		if retry > 0 {
			_, err := tx.QueryRow("SELECT id FROM worker_runs WHERE id=? AND job_code=? AND status IN ('failed','dead') FOR UPDATE", retry, code)
			if err == mydb.ErrNoRows {
				return ErrWorkerRetry
			}
			if err != nil {
				return err
			}
		}
		active, err := busy(tx, code)
		if err != nil {
			return err
		}
		if active {
			return ErrWorkerBusy
		}
		_, id, err = tx.Exec(`INSERT INTO worker_runs(job_code,dedupe_key,trigger_type,max_attempts,
 scheduled_at,retry_of,request_id,admin_id) VALUES(?,?,?,?,NOW(),NULLIF(?,0),?,?)`,
			code, kind+":"+rand.Text(), kind, row["max_attempts"], retry, request, admin)
		if err != nil {
			return err
		}
		_, _, err = tx.Exec("UPDATE worker_jobs SET last_run_at=NOW() WHERE code=?", code)
		return err
	})
	return id, err
}
