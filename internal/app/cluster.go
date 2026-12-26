package app

import (
	"aiapigo/internal/mydb"
	"context"
	"errors"
	"os"
	"strconv"
	"strings"
	"time"
)

func poolSize(key string, fallback int) int {
	n, e := strconv.Atoi(os.Getenv(key))
	if e != nil || n < 2 || n > 1024 {
		return fallback
	}
	return n
}
func (a *App) MigrateLocked() error {
	return a.DB.WithMigrationLock(func() error {
		row, e := a.DB.QueryRow("SELECT svalue FROM settings WHERE skey=?", migrateMarkKey)
		if e != nil && e != mydb.ErrNoRows {
			return e
		}
		if e == nil {
			v, _, _ := strings.Cut(valStrRow(row, "svalue"), ":")
			n, _ := strconv.Atoi(v)
			if n > currentSchemaVersion {
				return errors.New("schema newer than binary, refusing to downgrade")
			}
		}
		a.RunMigrations()
		if !a.SchemaReady() {
			return errors.New("migration incomplete, check database logs")
		}
		return nil
	})
}
func (a *App) SchemaReady() bool {
	if a == nil || a.DB == nil || a.schemaTarget == "" {
		return false
	}
	row, e := a.DB.QueryRow("SELECT svalue FROM settings WHERE skey=?", migrateMarkKey)
	return e == nil && valStrRow(row, "svalue") == a.schemaTarget
}

// This loop must run on every node, independent of globally deduplicated jobs.
func (a *App) WatchCluster(ctx context.Context, beat func() bool) {
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	last := ""
	for {
		if beat != nil && beat() {
			a.Redis.SetEX("ha:worker", 15, "1")
		}
		_ = a.syncSettingsVersion()
		v, err := a.Redis.Get("ha:cache_version")
		if err == nil && v != last {
			if a.l1 != nil {
				a.l1.clear()
			}
			last = v
		}
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}
func (a *App) NotifyCacheChange() {
	if a.Redis != nil {
		_, _ = a.Redis.DoPrefixed("INCR", "ha:cache_version")
	}
}
