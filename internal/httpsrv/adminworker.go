package httpsrv

import (
	"aiapigo/internal/app"
	"aiapigo/internal/mydb"
	"aiapigo/internal/observability"
	"fmt"
	"net/http"
	"strconv"
	"time"
)

func init() {
	routes := map[string]adminRoute{}
	for _, name := range []string{"worker_jobs", "worker_runs", "worker_stats", "worker_run_detail"} {
		routes[name] = adminRoute{h: adminWorker, perm: "worker:read", ro: true}
	}
	for _, name := range []string{"worker_job_save", "worker_job_toggle", "worker_run_now", "worker_run_retry"} {
		routes[name] = adminRoute{h: adminWorker, perm: "worker:operate"}
	}
	registerAdminModule("worker", "任务中心", routes)
}

func workerReply(w http.ResponseWriter, key string, value any, err error) {
	switch err {
	case nil:
		apiOK(w, map[string]any{key: value})
	case app.ErrWorkerBusy, app.ErrWorkerRetry:
		apiErr(w, err.Error(), 409)
	case app.ErrWorkerPolicy:
		apiErr(w, err.Error(), 400)
	case mydb.ErrNoRows:
		apiErr(w, "未找到任务或执行记录", 404)
	default:
		apiErr(w, "任务中心操作失败", 500)
	}
}
func adminWorker(s *Server, w http.ResponseWriter, r *http.Request, route string, sess *session) {
	q := r.URL.Query()
	switch route {
	case "worker_jobs", "worker_stats":
		list, err := s.App.WorkerList(q.Get("group"), route == "worker_stats")
		workerReply(w, "jobs", list, err)
	case "worker_run_detail":
		id, err := strconv.ParseInt(q.Get("id"), 10, 64)
		if err != nil || id <= 0 {
			apiErr(w, "执行编号无效", 400)
			return
		}
		row, err := s.App.WorkerDetail(id)
		workerReply(w, "run", row, err)
	case "worker_runs":
		limit, _ := strconv.Atoi(q.Get("limit"))
		if limit < 1 {
			limit = 30
		}
		offset, _ := strconv.Atoi(q.Get("offset"))
		for _, key := range []string{"from", "to"} {
			if v := q.Get(key); v != "" {
				if _, err := time.Parse(time.DateTime, v); err != nil {
					apiErr(w, "日期格式无效", 400)
					return
				}
			}
		}
		rows, err := s.App.WorkerRuns(q.Get("job_code"), q.Get("status"), q.Get("from"), q.Get("to"), min(limit, 100), max(offset, 0))
		workerReply(w, "runs", rows, err)
	default:
		if sess == nil || sess.UID <= 0 {
			apiErr(w, "请先登录", 401)
			return
		}
		if !s.allowWorkerWrite(sess.UID) {
			apiErr(w, "每分钟最多操作 30 次", 429)
			return
		}
		body, err := decodeJSONBodyMax(r, 4096)
		if err != nil {
			apiErr(w, "参数错误", 400)
			return
		}
		code, _ := body["code"].(string)
		if route == "worker_run_now" || route == "worker_run_retry" {
			var retry int64
			if route == "worker_run_retry" {
				rawID := fmt.Sprint(body["id"])
				if n, ok := body["id"].(float64); ok {
					rawID = strconv.FormatFloat(n, 'f', -1, 64)
				}
				retry, err = strconv.ParseInt(rawID, 10, 64)
				if err != nil || retry <= 0 {
					apiErr(w, "执行编号无效", 400)
					return
				}
			}
			id, err := s.App.WorkerManual(code, retry, observability.RequestIDFrom(r.Context()), sess.UID)
			workerReply(w, "id", id, err)
			return
		}
		delete(body, "code")
		values := map[string]int{}
		for k, v := range body {
			n, e := strconv.Atoi(fmt.Sprint(v))
			if e != nil || route == "worker_job_toggle" && k != "enabled" {
				apiErr(w, "参数错误", 400)
				return
			}
			values[k] = n
		}
		workerReply(w, "code", code, s.App.WorkerSave(code, values))
	}
}

func (s *Server) allowWorkerWrite(uid int) bool {
	if s.App != nil && s.App.Cluster {
		if s.App.Redis == nil {
			return false
		}
		n, err := s.App.Redis.IncrWithTTL("worker:write:"+strconv.Itoa(uid)+":"+strconv.FormatInt(time.Now().Unix()/60, 10), 120)
		return err == nil && n <= 30
	}
	s.workerMu.Lock()
	defer s.workerMu.Unlock()
	minute := time.Now().Unix() / 60
	if minute != s.workerMinute || s.workerWrites == nil {
		s.workerWrites = make(map[int]int)
		s.workerMinute = minute
	}
	s.workerWrites[uid]++
	return s.workerWrites[uid] <= 30
}
