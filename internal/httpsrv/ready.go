package httpsrv

import (
	"aiapigo/internal/config"
	"net/http"
)

func (s *Server) SetDraining() { s.draining.Store(true) }
func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, 200, map[string]any{"ok": true})
}
func (s *Server) handleReady(w http.ResponseWriter, r *http.Request) {
	if s.draining.Load() || s.App == nil || s.App.DB == nil || s.App.Redis == nil {
		w.Header().Set("Retry-After", "2")
		writeJSON(w, 503, map[string]any{"ok": false})
		return
	}
	db := s.App.SchemaReady()
	redis := s.App.Redis.Ping() == nil
	workerOK := false
	if redis {
		v, e := s.App.Redis.Get("ha:worker")
		workerOK = e == nil && v == "1"
	}
	ok := db && redis && workerOK && !s.draining.Load()
	status := 200
	if !ok {
		status = 503
		w.Header().Set("Retry-After", "2")
	}
	data := map[string]any{"ok": ok, "db": db, "redis": redis, "worker": workerOK}
	if s.healthDetailAllowed(r) {
		cfg := s.App.Cfg
		fp := config.FileFingerprint(cfg.Root)
		data["db_name"] = cfg.DB.Name
		data["config_stale"] = fp != "" && fp != cfg.Fingerprint
		data["config_fingerprint"] = cfg.Fingerprint
	}
	writeJSON(w, status, data)
}
