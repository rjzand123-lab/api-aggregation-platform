package app

import (
	"crypto/rand"
	"encoding/json"
	"errors"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// Local at-least-once fallback for sanitized entries when the database is unavailable.
var spoolMu sync.Mutex

func (a *App) spoolDir() string {
	if a == nil || a.Cfg == nil || a.Cfg.RuntimeDir == "" {
		return ""
	}
	return filepath.Join(a.Cfg.RuntimeDir, "audit-pending")
}
func (a *App) spoolAudit(entries []AdminAuditEntry) error {
	spoolMu.Lock()
	defer spoolMu.Unlock()
	dir := a.spoolDir()
	if dir == "" {
		return errors.New("no runtime directory")
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	files, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	if len(files) >= 1024 {
		return errors.New("audit spool full")
	}
	data, err := json.Marshal(entries)
	if err != nil {
		return err
	}
	name := filepath.Join(dir, time.Now().UTC().Format("20060102150405.000000000")+"-"+rand.Text())
	if err = os.WriteFile(name+".tmp", data, 0600); err != nil {
		return err
	}
	return os.Rename(name+".tmp", name+".json")
}
func (a *App) replayAudit() {
	if a == nil || a.DB == nil || a.spoolDir() == "" {
		return
	}
	spoolMu.Lock()
	defer spoolMu.Unlock()
	files, err := os.ReadDir(a.spoolDir())
	if err != nil {
		return
	}
	n := 0
	for _, f := range files {
		if n >= 8 {
			return
		}
		if !f.Type().IsRegular() || !strings.HasSuffix(f.Name(), ".json") {
			continue
		}
		path := filepath.Join(a.spoolDir(), f.Name())
		var entries []AdminAuditEntry
		raw, e := os.ReadFile(path)
		if e != nil || json.Unmarshal(raw, &entries) != nil || len(entries) == 0 {
			log.Print("[audit] malformed audit spool file")
			continue
		}
		if a.insertAdminAudit(entries) != nil || os.Remove(path) != nil {
			return
		}
		n++
	}
}
func (a *App) StartAuditRecovery() {
	auditQ.app.Store(a)
	auditQ.start()
}
