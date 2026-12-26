package app

import (
	"aiapigo/internal/ext"
	sdk "aiapigo/sdk/go"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"strings"
	"time"
)

type PluginInput struct {
	ID       int64        `json:"id"`
	Endpoint string       `json:"endpoint"`
	Manifest sdk.Manifest `json:"manifest"`
	Approved []string     `json:"approved"`
	Enabled  *bool        `json:"enabled"`
}

func (a *App) PluginList(calls bool) ([]map[string]any, error) {
	if calls {
		return a.DB.Query("SELECT id,plugin_id,call_id,request_id,capability,action,outcome,elapsed_ms,created_at FROM plugin_calls ORDER BY id DESC LIMIT 200")
	}
	return a.DB.Query("SELECT id,name,endpoint,manifest,approved,key_id,enabled,updated_at FROM plugins ORDER BY id")
}
func (a *App) PluginChange(route string, p PluginInput) (map[string]any, error) {
	var n, id int64
	var err error
	result := map[string]any{}
	switch route {
	case "plugin_save", "plugin_rotate_secret":
		secret := rand.Text() + rand.Text()
		encrypted, e := a.KeyEncrypt(secret)
		if e != nil {
			return nil, e
		}
		if route == "plugin_save" {
			if ext.Origin(p.Endpoint) != nil || !ext.Approved(p.Manifest, p.Approved) {
				return nil, ext.ErrPolicy
			}
			m, _ := json.Marshal(p.Manifest)
			g, _ := json.Marshal(p.Approved)
			n, id, err = a.DB.Exec("INSERT INTO plugins(name,endpoint,manifest,approved,secret_enc) VALUES(?,?,?,?,?)", p.Manifest.Name, p.Endpoint, string(m), string(g), encrypted)
			result["id"] = id
		} else {
			n, _, err = a.DB.Exec("UPDATE plugins SET secret_enc=?,key_id=key_id+1,enabled=0 WHERE id=?", encrypted, p.ID)
		}
		result["secret"] = secret
	case "plugin_uninstall":
		n, _, err = a.DB.Exec("DELETE FROM plugins WHERE id=? AND enabled=0", p.ID)
	case "plugin_toggle":
		if p.Enabled == nil {
			return nil, ext.ErrPolicy
		}
		if *p.Enabled {
			remote, _, e := a.loadPlugin(p.ID, false)
			if e != nil {
				return nil, e
			}
			if !ext.Approved(remote.Manifest, remote.Grants) {
				return nil, ext.ErrPolicy
			}
		}
		n, _, err = a.DB.Exec("UPDATE plugins SET enabled=? WHERE id=?", *p.Enabled, p.ID)
	default:
		return nil, ext.ErrPolicy
	}
	if err != nil {
		return nil, err
	}
	if n != 1 {
		return nil, ext.ErrPolicy
	}
	return result, nil
}
func (a *App) loadPlugin(id int64, enabled bool) (ext.Remote, int64, error) {
	var p ext.Remote
	row, e := a.DB.QueryRow("SELECT name,endpoint,manifest,approved,secret_enc,enabled,last_alert FROM plugins WHERE id=?", id)
	if e != nil || enabled && intOf(row, "enabled") != 1 {
		return p, 0, ext.ErrPolicy
	}
	p.Endpoint = valStrRow(row, "endpoint")
	encrypted := valStrRow(row, "secret_enc")
	if !strings.HasPrefix(encrypted, "v2:") {
		return p, 0, ext.ErrPolicy
	}
	p.Secret = a.KeyDecrypt(encrypted)
	if len(p.Secret) < 32 || ext.Origin(p.Endpoint) != nil || json.Unmarshal([]byte(valStrRow(row, "manifest")), &p.Manifest) != nil ||
		json.Unmarshal([]byte(valStrRow(row, "approved")), &p.Grants) != nil || p.Manifest.Name != valStrRow(row, "name") || !ext.Approved(p.Manifest, p.Grants) {
		return ext.Remote{}, 0, ext.ErrPolicy
	}
	return p, valIntRow(row, "last_alert"), nil
}
func (a *App) PluginInvoke(ctx context.Context, id int64, requestID, capability, action string, payload any) (json.RawMessage, error) {
	start := time.Now()
	call := sdk.Request{ID: sdk.RandomID(), RequestID: truncateRunes(requestID, 64), Capability: capability, Action: action}
	p, _, err := a.loadPlugin(id, true)
	var res json.RawMessage
	if err == nil {
		call.Payload, err = json.Marshal(payload)
	}
	if err == nil {
		res, err = p.Invoke(ctx, call)
	}
	outcome := "ok"
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		outcome = "timeout"
	case errors.Is(err, ext.ErrPolicy), errors.Is(err, ext.ErrBusy):
		outcome = "rejected"
	case err != nil:
		outcome = "failed"
	}
	_, _, logErr := a.DB.Exec("INSERT INTO plugin_calls(plugin_id,call_id,request_id,capability,action,outcome,elapsed_ms) VALUES(?,?,?,?,?,?,?)", id, call.ID, call.RequestID, capability, action, outcome, time.Since(start).Milliseconds())
	if err == nil && logErr != nil {
		return nil, logErr
	}
	return res, err
}
