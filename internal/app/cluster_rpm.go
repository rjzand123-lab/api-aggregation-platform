package app

import (
	"aiapigo/internal/mydb"
	"errors"
)

const admitScript = `
for i,key in ipairs(KEYS) do
 if tonumber(redis.call('GET',key) or '0')>=tonumber(ARGV[1]) then return 0 end
end
for i,key in ipairs(KEYS) do
 redis.call('INCR',key)
 redis.call('EXPIRE',key,120)
end
return 1`

func (a *App) admitRPM(minute, key, ip string, limit int) bool {
	keys := []string{key}
	if ip != "" {
		keys = append(keys, ip)
	}
	if a.Redis != nil {
		args := []any{"EVAL", admitScript, len(keys)}
		for _, k := range keys {
			args = append(args, a.Redis.Key(k+":"+minute))
		}
		if v, e := a.Redis.Do(append(args, limit)...); e == nil {
			return v == int64(1)
		}
	}
	if a.DB == nil {
		return false
	}
	// Fixed key order prevents deadlocks. An over-limit IP also rolls back the key increment.
	return a.DB.Tx(func(tx *mydb.Tx) error {
		for _, k := range keys {
			if _, _, e := tx.Exec("INSERT INTO rate_counters(ckey,period,count) VALUES(?,?,1) ON DUPLICATE KEY UPDATE count=count+1", k, minute); e != nil {
				return e
			}
			row, e := tx.QueryRow("SELECT count FROM rate_counters WHERE ckey=? AND period=? FOR UPDATE", k, minute)
			if e != nil {
				return e
			}
			if intOf(row, "count") > limit {
				return errors.New("over limit")
			}
		}
		return nil
	}) == nil
}
