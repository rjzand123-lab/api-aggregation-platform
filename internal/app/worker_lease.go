package app

import (
	"aiapigo/internal/mydb"
	"aiapigo/internal/worker"
	"crypto/rand"
	"encoding/json"
	"errors"
)

func (s workerDB) Claim(jobs worker.Registry, orders bool) (*worker.Run, error) {
	// Only candidate discovery is unlocked. Serialize decisions on the job row, including manual runs.
	rows, err := s.DB.Query(`SELECT r.job_code,MIN(r.scheduled_at) AS due FROM worker_runs r
 JOIN worker_jobs j ON j.code=r.job_code WHERE r.status='pending' AND r.scheduled_at<=NOW()
 AND (j.group_name='orders')=? GROUP BY r.job_code
 ORDER BY due,FIELD(r.job_code,'pay_expire','deliver_recover','purge_pay_orders'),r.job_code`, orders)
	if err != nil {
		return nil, err
	}
	for _, row := range rows {
		j, ok := jobs[valStrRow(row, "job_code")]
		if !ok {
			continue
		}
		var run *worker.Run
		err = s.DB.Tx(func(tx *mydb.Tx) error {
			policy, err := lockJob(tx, j.Code)
			if err != nil {
				return err
			}
			j.Timeout = intOf(policy, "timeout_sec")
			j.Concurrency = intOf(policy, "concurrency")
			count, err := tx.QueryRow("SELECT COUNT(*) n FROM worker_runs WHERE job_code=? AND status='running'", j.Code)
			if err != nil || intOf(count, "n") >= j.Concurrency {
				return err
			}
			item, err := tx.QueryRow(`SELECT id,attempt,max_attempts FROM worker_runs
 WHERE job_code=? AND status='pending' AND scheduled_at<=NOW() ORDER BY scheduled_at,id LIMIT 1 FOR UPDATE`, j.Code)
			if err == mydb.ErrNoRows {
				return nil
			}
			if err != nil {
				return err
			}
			run = &worker.Run{ID: valIntRow(item, "id"), Owner: rand.Text(), Job: j, Attempt: intOf(item, "attempt") + 1, Limit: intOf(item, "max_attempts")}
			_, _, err = tx.Exec(`UPDATE worker_runs SET status='running',started_at=NOW(),attempt=attempt+1,
 lease_owner=?,lease_until=DATE_ADD(NOW(),INTERVAL ? SECOND) WHERE id=? AND status='pending'`, run.Owner, j.Timeout+30, run.ID)
			return err
		})
		if err != nil {
			return nil, err
		}
		if run != nil {
			return run, nil
		}
	}
	return nil, nil
}

const workerOwned = " WHERE id=? AND status='running' AND lease_owner=? AND lease_until>=NOW()"

func (s workerDB) Renew(r worker.Run) (bool, error) {
	n, _, err := s.DB.Exec("UPDATE worker_runs SET lease_until=DATE_ADD(NOW(),INTERVAL ? SECOND)"+workerOwned, r.Job.Timeout+30, r.ID, r.Owner)
	return n == 1, err
}
func (s workerDB) Release(r worker.Run) error {
	_, _, err := s.DB.Exec(`UPDATE worker_runs SET status='pending',scheduled_at=NOW(),lease_owner=NULL,
 lease_until=NULL,attempt=attempt-1,started_at=NULL`+workerOwned, r.ID, r.Owner)
	return err
}

func (s workerDB) Finish(r worker.Run, o worker.Outcome) error {
	return s.finish(r, o, false)
}

func (s workerDB) finish(r worker.Run, o worker.Outcome, expired bool) error {
	msg := SanitizeLogText(o.Message, 512)
	o.Result.Summary = SanitizeLogText(o.Result.Summary, 512)
	data, err := json.Marshal(o.Result)
	if err != nil {
		return err
	}
	predicate := workerOwned
	if expired {
		predicate = " WHERE id=? AND status='running' AND lease_owner=? AND lease_until<NOW()"
	}
	return s.DB.Tx(func(tx *mydb.Tx) error {
		alert := o.Status == "dead" || o.Result.Alert
		n, _, err := tx.Exec(`UPDATE worker_runs SET status=?,lease_owner=NULL,lease_until=NULL,
 scheduled_at=IF(?='pending',DATE_ADD(NOW(),INTERVAL ? SECOND),scheduled_at),
 finished_at=IF(?='pending',NULL,NOW()),duration_ms=?,error_code=?,error_summary=?,result_json=?,
 reclaim_count=reclaim_count+?,alert_pending=?`+predicate,
			o.Status, o.Status, o.Delay, o.Status, o.Duration, o.ErrorCode, msg, string(data), expired, alert, r.ID, r.Owner)
		if err != nil {
			return err
		}
		if n == 0 {
			if expired {
				return nil
			}
			return errors.New("worker lease lost")
		}
		_, _, err = tx.Exec(`INSERT INTO worker_attempts(run_id,attempt,started_at,finished_at,duration_ms,error_code,error_summary)
 SELECT id,attempt,started_at,NOW(),duration_ms,error_code,error_summary FROM worker_runs WHERE id=?`, r.ID)
		return err
	})
}

func (s workerDB) Reap() error {
	rows, err := s.DB.Query(`SELECT id,lease_owner,attempt,reclaim_count,max_attempts,
 TIMESTAMPDIFF(SECOND,started_at,NOW())*1000 elapsed FROM worker_runs
 WHERE status='running' AND lease_until<NOW() ORDER BY lease_until LIMIT 100`)
	if err != nil {
		return err
	}
	for _, row := range rows {
		r := worker.Run{ID: valIntRow(row, "id"), Owner: valStrRow(row, "lease_owner")}
		status := "pending"
		if max(intOf(row, "attempt"), intOf(row, "reclaim_count")+1) >= intOf(row, "max_attempts") {
			status = "dead"
		}
		if err := s.finish(r, worker.Outcome{Status: status, ErrorCode: "lease_expired", Message: "租约过期", Duration: valIntRow(row, "elapsed")}, true); err != nil {
			return err
		}
	}
	return nil
}
