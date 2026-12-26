package app

import (
	"aiapigo/internal/mydb"
	"errors"
	"strings"
)

const workerStatsSQL = `SELECT job_code,COUNT(*) total,SUM(status='dead') dead,
 SUM(status='failed' OR (status='pending' AND attempt>0) OR status='dead') failed,
 ROUND(100*SUM(status='succeeded')/NULLIF(SUM(status IN ('succeeded','failed','dead')),0),2) success_rate,
 ROUND(AVG(IF(finished_at IS NULL,NULL,duration_ms))) avg_ms
 FROM worker_runs WHERE created_at>=DATE_SUB(NOW(),INTERVAL 24 HOUR) GROUP BY job_code`

func (a *App) WorkerList(group string, stats bool) ([]map[string]any, error) {
	fields := "j.*,s.total,s.dead,s.failed,s.success_rate,s.avg_ms"
	if stats {
		fields = "j.code,j.name,j.group_name,s.total,s.dead,s.failed,s.success_rate,s.avg_ms"
	}
	return a.DB.Query("SELECT "+fields+" FROM worker_jobs j LEFT JOIN ("+workerStatsSQL+") s ON j.code=s.job_code WHERE (?='' OR j.group_name=?) ORDER BY j.group_name,j.code", group, group)
}

func (a *App) WorkerRuns(job, status, from, to string, limit, offset int) ([]map[string]any, error) {
	var args []any
	where := []string{"1=1"}
	for _, f := range []struct{ k, v string }{{"job_code=?", job}, {"status=?", status}, {"created_at>=?", from}, {"created_at<=?", to}} {
		if f.v != "" {
			where = append(where, f.k)
			args = append(args, f.v)
		}
	}
	args = append(args, limit, offset)
	return a.DB.Query("SELECT id,job_code,status,attempt,max_attempts,trigger_type,retry_of,scheduled_at,started_at,finished_at,duration_ms,error_summary FROM worker_runs WHERE "+strings.Join(where, " AND ")+" ORDER BY id DESC LIMIT ? OFFSET ?", args...)
}
func (a *App) WorkerDetail(id int64) (map[string]any, error) {
	row, err := a.DB.QueryRow(`SELECT id,job_code,status,attempt,max_attempts,trigger_type,retry_of,request_id,admin_id,
 scheduled_at,started_at,finished_at,duration_ms,error_code,error_summary,result_json,lease_until,reclaim_count
 FROM worker_runs WHERE id=?`, id)
	if err != nil {
		return nil, err
	}
	row["attempts"], err = a.DB.Query("SELECT * FROM worker_attempts WHERE run_id=? ORDER BY attempt", id)
	return row, err
}

var ErrWorkerPolicy = errors.New("无效的任务参数")

func (a *App) WorkerSave(code string, values map[string]int) error {
	j, ok := a.workerJobs()[code]
	if !ok || len(values) == 0 {
		return ErrWorkerPolicy
	}
	var args []any
	var cols []string
	for col, n := range values {
		switch col {
		case "enabled":
			if n != 0 && n != 1 {
				return ErrWorkerPolicy
			}
		case "timeout_sec":
			if n < 1 || n > j.Timeout {
				return ErrWorkerPolicy
			}
		case "max_attempts":
			if n < 1 || n > j.MaxAttempts {
				return ErrWorkerPolicy
			}
		case "concurrency":
			if n < 1 || n > j.Concurrency {
				return ErrWorkerPolicy
			}
		default:
			return ErrWorkerPolicy
		}
		cols = append(cols, col+"=?")
		args = append(args, n)
	}
	return a.DB.Tx(func(tx *mydb.Tx) error {
		if _, err := lockJob(tx, code); err != nil {
			return err
		}
		_, _, err := tx.Exec("UPDATE worker_jobs SET "+strings.Join(cols, ",")+" WHERE code=?", append(args, code)...)
		return err
	})
}
