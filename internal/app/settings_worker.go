package app

import (
	"aiapigo/internal/mydb"
	"aiapigo/internal/settings"
	"errors"
	"strings"
)

func (a *App) SettingSetSpec(key, value string) error {
	s, ok := settings.Get(key)
	if !ok || s.Restricted {
		return errors.New("未知配置或需使用专用设置入口")
	}
	return a.SettingPut(key, value)
}

// SettingSnapshot reads once without populating L1 with editor defaults.
// Old readers have call-specific defaults and must not inherit a blank editor value.
func (a *App) SettingSnapshot(specs []settings.Spec) (map[string]string, error) {
	values := map[string]string{}
	var keys []any
	for _, spec := range specs {
		if spec.Secret {
			values[spec.Key] = "***"
			continue
		}
		values[spec.Key] = spec.Default
		keys = append(keys, spec.Key)
	}
	if len(keys) == 0 || a.DB == nil {
		return values, nil
	}
	rows, err := a.DB.Query("SELECT skey,svalue FROM settings WHERE skey IN ("+strings.Repeat("?,", len(keys)-1)+"?)", keys...)
	if err != nil {
		return nil, err
	}
	for _, r := range rows {
		spec, ok := settings.Get(valStrRow(r, "skey"))
		if !ok || spec.Secret {
			continue
		}
		if v, err := settings.Validate(spec, valStrRow(r, "svalue")); err == nil {
			values[spec.Key] = v
		}
	}
	return values, nil
}
func (a *App) SettingGetSpec(key string) (string, bool) {
	s, ok := settings.Get(key)
	if !ok {
		return "", false
	}
	if s.Secret {
		return "***", true
	}
	value, err := settings.Validate(s, a.SettingGet(key, s.Default))
	if err != nil {
		return s.Default, true
	}
	return value, true
}
func (a *App) syncSettingsVersion() error {
	row, err := a.DB.QueryRow("SELECT svalue FROM settings WHERE skey='settings.version'")
	if err == mydb.ErrNoRows {
		return nil
	}
	if err != nil {
		return err
	}
	v := valStrRow(row, "svalue")
	a.settingsMu.Lock()
	defer a.settingsMu.Unlock()
	if v != a.settingsVersion {
		if a.l1 != nil {
			a.l1.delPrefix("setting:")
		}
		a.settingsVersion = v
	}
	return nil
}
