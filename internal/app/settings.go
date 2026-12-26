// settings 表读写与进程序内缓存。
//
// 与 PHP 的 common/settings.php 对齐：key-value 表，UPSERT 写。
// PHP 侧没有缓存 settings（每次查库），Go 侧为了减少热路径查询加了 5s 进程内缓存，
// 写操作立即失效，语义上仍然一致（最多 5s 才能在其它实例看到，但本实例立即）。
package app

import (
	"time"

	"aiapigo/internal/mydb"
	"aiapigo/internal/settings"
)

// SettingGet 读配置项，键不存在返回 def
func (a *App) SettingGet(key, def string) string {
	// 缓存未初始化（单测里只构造了最小 App）时直接走缺省：
	// l1 为 nil 时调 a.l1.get 会 panic，而这段逻辑本身与缓存无关。
	if a.l1 == nil {
		return def
	}
	cacheKey := "setting:" + key
	if v, ok := a.l1.get(cacheKey); ok {
		if s, ok := v.(string); ok {
			return s
		}
	}
	// 未接数据库（安装向导阶段/单测）时按缺省值处理，不能让 nil DB panic
	if a.DB == nil {
		a.l1.set(cacheKey, def, 5*time.Second)
		return def
	}
	row, err := a.DB.QueryRow("SELECT svalue FROM settings WHERE skey = ? LIMIT 1", key)
	if err != nil {
		if err != mydb.ErrNoRows {
			// 表不存在（安装早期）也按缺省处理，与 PHP 行为一致
		}
		a.l1.set(cacheKey, def, 5*time.Second)
		return def
	}
	v, _ := row["svalue"].(string)
	a.l1.set(cacheKey, v, 5*time.Second)
	return v
}

// SettingPut 写配置项（UPSERT）
func (a *App) SettingPut(key, value string) error {
	if spec, ok := settings.Get(key); ok {
		normalized, err := settings.Validate(spec, value)
		if err != nil {
			return err
		}
		value = normalized
	}
	if a.DB == nil {
		return nil
	}
	err := a.DB.Tx(func(tx *mydb.Tx) error {
		_, _, err := tx.Exec("INSERT INTO settings (skey,svalue) VALUES (?,?) ON DUPLICATE KEY UPDATE svalue=VALUES(svalue)", key, value)
		if err != nil {
			return err
		}
		_, _, err = tx.Exec("INSERT INTO settings (skey,svalue) VALUES ('settings.version','1') ON DUPLICATE KEY UPDATE svalue=CAST(svalue AS UNSIGNED)+1")
		return err
	})
	if err == nil && a.l1 != nil {
		a.l1.del("setting:" + key)
	}
	return err
}

// SettingInt 读整型配置
func (a *App) SettingInt(key string, def int) int {
	s := a.SettingGet(key, "")
	if s == "" {
		return def
	}
	n := 0
	neg := false
	for i := 0; i < len(s); i++ {
		c := s[i]
		if i == 0 && c == '-' {
			neg = true
			continue
		}
		if c < '0' || c > '9' {
			return def
		}
		n = n*10 + int(c-'0')
	}
	if neg {
		n = -n
	}
	return n
}
