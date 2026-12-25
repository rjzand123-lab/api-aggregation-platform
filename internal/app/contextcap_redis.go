// ctxCapCache 的 Redis 共享层：多实例共享「源 + 模型」已学到的容量。
//
// 键 `ctxcap:{sourceID}:{model}`，值 JSON {max_ok_chars,fail_chars,updated_at,version}。
// 开关 ctxcap_redis 默认 "1"，TTL 默认 3600s（ctxcap_redis_ttl_sec 可覆盖）；
// Redis 为 nil/不可用时静默降级，不影响本地缓存与 DB。
package app

import (
	"encoding/json"
	"strings"
	"time"
)

// ctxCapRedisVersion 共享键的版本，结构变更时递增以便旧值失效
const ctxCapRedisVersion = 1

// ctxCapRedisValue Redis 共享键的值结构
type ctxCapRedisValue struct {
	MaxOKChars int   `json:"max_ok_chars"`
	FailChars  int   `json:"fail_chars"`
	UpdatedAt  int64 `json:"updated_at"`
	Version    int   `json:"version"`
}

// ctxCapRedisKey Redis 共享键
func ctxCapRedisKey(sourceID int, model string) string {
	return "ctxcap:" + Itoa(sourceID) + ":" + model
}

// ctxCapRedisEnabled 是否启用 Redis 共享（settings ctxcap_redis，默认 "1"）
func (a *App) ctxCapRedisEnabled() bool {
	if a == nil {
		return false
	}
	return strings.TrimSpace(a.SettingGet("ctxcap_redis", "1")) == "1"
}

// ctxCapRedisTTL Redis 共享键 TTL（秒），settings ctxcap_redis_ttl_sec 可覆盖
func (a *App) ctxCapRedisTTL() int {
	ttl := ctxCapRedisDefaultTTL
	if a != nil {
		if n := a.SettingInt("ctxcap_redis_ttl_sec", 0); n > 0 {
			ttl = n
		}
	}
	return ttl
}

// ctxCapRedisGet 从 Redis 读共享容量；未启用/Redis nil/不可用/解析失败返回 false
func (a *App) ctxCapRedisGet(sourceID int, model string) (CtxCapRecord, bool) {
	if a == nil || a.Redis == nil || !a.ctxCapRedisEnabled() {
		return CtxCapRecord{}, false
	}
	raw, err := a.Redis.Get(ctxCapRedisKey(sourceID, model))
	if err != nil || raw == "" {
		return CtxCapRecord{}, false
	}
	var v ctxCapRedisValue
	if err := json.Unmarshal([]byte(raw), &v); err != nil {
		return CtxCapRecord{}, false
	}
	if v.Version != 0 && v.Version != ctxCapRedisVersion {
		// 版本不认识：当缓存未命中，下次写入会覆盖
		return CtxCapRecord{}, false
	}
	return CtxCapRecord{MaxOKChars: v.MaxOKChars, MinFailChars: v.FailChars}, true
}

// ctxCapRedisSet 把容量写入 Redis 共享键；失败静默（热路径不因缓存失败报错）
func (a *App) ctxCapRedisSet(sourceID int, model string, rec CtxCapRecord) {
	if a == nil || a.Redis == nil || !a.ctxCapRedisEnabled() {
		return
	}
	v := ctxCapRedisValue{
		MaxOKChars: rec.MaxOKChars,
		FailChars:  rec.MinFailChars,
		UpdatedAt:  time.Now().Unix(),
		Version:    ctxCapRedisVersion,
	}
	b, err := json.Marshal(v)
	if err != nil {
		return
	}
	_ = a.Redis.SetEX(ctxCapRedisKey(sourceID, model), a.ctxCapRedisTTL(), string(b))
}

// CtxCapInvalidate 失效某源某模型的本地与 Redis 缓存
//
// 模型映射变更（model_alias.go）或管理端重置容量时调用；签名新增，不影响旧调用点。
func (a *App) CtxCapInvalidate(sourceID int, model string) {
	if sourceID <= 0 || model == "" {
		return
	}
	ctxCapDelete(ctxCapKey(sourceID, model))
	if a != nil && a.Redis != nil && a.ctxCapRedisEnabled() {
		_, _ = a.Redis.Del(ctxCapRedisKey(sourceID, model))
	}
}
