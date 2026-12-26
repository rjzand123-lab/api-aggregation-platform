package app

import (
	"aiapigo/internal/ext"
	"aiapigo/internal/mydb"
	"aiapigo/internal/worker"
	"context"
	"errors"
	"fmt"
)

func (s *workerTasks) pluginAlerts(ctx context.Context) (worker.Result, error) {
	a := s.app
	rows, err := a.DB.Query("SELECT id FROM plugins WHERE enabled=1")
	if err != nil {
		return worker.Result{}, err
	}
	fails, total := 0, 0
	for _, row := range rows {
		id := valIntRow(row, "id")
		p, cursor, e := a.loadPlugin(id, true)
		if e != nil {
			fails++
			continue
		}
		if _, e = ext.Resolve(p.Manifest, p.Grants, "notifier", "send"); e != nil {
			continue
		}
		alerts, e := a.DB.Query("SELECT id,severity,rule_id,fired_at FROM alerts WHERE id>? ORDER BY id LIMIT 25", cursor)
		if e != nil {
			return worker.Result{}, e
		}
		for _, event := range alerts {
			if ctx.Err() != nil {
				return worker.Result{}, ctx.Err()
			}
			key := valIntRow(event, "id")
			_, e = a.PluginInvoke(ctx, id, fmt.Sprintf("alert-%d", key), "notifier", "send", event)
			if e != nil {
				fails++
				break
			}
			if _, _, e = a.DB.Exec("UPDATE plugins SET last_alert=GREATEST(last_alert,?) WHERE id=?", key, id); e != nil {
				return worker.Result{}, e
			}
			total++
		}
	}
	r := worker.Result{Summary: "插件告警发送", Count: int64(total)}
	if fails > 0 {
		return r, errors.New("通知插件调用失败")
	}
	return r, nil
}
func (a *App) PluginExport(ctx context.Context, id int64, rid string, after int64) error {
	rows, e := a.DB.Query("SELECT id,job_code,status,attempt,duration_ms FROM worker_runs WHERE id>? ORDER BY id LIMIT 100", after)
	if e != nil {
		return e
	}
	_, e = a.PluginInvoke(ctx, id, rid, "exporter", "export", map[string]any{"dataset": "worker_runs", "rows": rows})
	return e
}

func (a *App) EnqueuePluginExport(id int64, rid string, after int64) (int64, error) {
	p, _, e := a.loadPlugin(id, true)
	if e != nil || after < 0 {
		return 0, ext.ErrPolicy
	}
	if _, e = ext.Resolve(p.Manifest, p.Grants, "exporter", "export"); e != nil {
		return 0, e
	}
	_, queueID, e := a.DB.Exec("INSERT INTO plugin_exports(plugin_id,after_id,request_id) VALUES(?,?,?)", id, after, truncateRunes(rid, 64))
	return queueID, e
}

// The scheduler's per-job lease serializes consumers. Deliveries are at least once.
func (s *workerTasks) sendExport(ctx context.Context) (worker.Result, error) {
	a := s.app
	row, e := a.DB.QueryRow("SELECT id,plugin_id,request_id,after_id FROM plugin_exports WHERE status='pending' ORDER BY id LIMIT 1")
	if e == mydb.ErrNoRows {
		return worker.Result{}, nil
	}
	if e != nil {
		return worker.Result{}, e
	}
	qid := valIntRow(row, "id")
	e = a.PluginExport(ctx, valIntRow(row, "plugin_id"), valStrRow(row, "request_id"), valIntRow(row, "after_id"))
	status := "succeeded"
	if e != nil {
		status = "pending"
	}
	_, _, updateErr := a.DB.Exec("UPDATE plugin_exports SET status=IF(attempt>=2 AND ?='pending','dead',?),attempt=attempt+1 WHERE status='pending' AND id=?", status, status, qid)
	if updateErr != nil {
		return worker.Result{}, updateErr
	}
	return worker.Result{Summary: fmt.Sprintf("导出 #%d", qid)}, e
}
