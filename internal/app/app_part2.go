// 本文件由 app.go 按职责拆分而来（原文件超 200 行硬上限）。
package app

import (
	"encoding/json"
	"fmt"
)

// CacheClear 清除缓存：sources = 源变更, keys = 密钥变更, all = 全部
// 必须与 PHP 侧 common/redis.php cache_clear 的清键范围一致。
func (a *App) CacheClear(kind string) {
	// 未接 Redis（安装向导阶段/单测）时只清进程内缓存，不能让 nil 直接 panic。
	// Redis 不可用是合法状态（缓存降级），不是错误。
	if a.Redis == nil {
		a.l1.del("sources_enabled")
		a.l1.delPrefix("sk:")
		a.l1.delPrefix("auth:")
		a.l1.delPrefix("user:")
		return
	}
	switch kind {
	case "sources":
		a.Redis.Del("sources_enabled")
		if keys, err := a.Redis.ScanAll("source_keys:*"); err == nil {
			a.Redis.Del(keys...)
		}
		if keys, err := a.Redis.ScanAll("rate:source:*"); err == nil {
			a.Redis.Del(keys...)
		}
		a.l1.del("sources_enabled")
		a.l1.delPrefix("sk:")
	case "keys":
		a.Redis.Del("sources_enabled")
		if keys, err := a.Redis.ScanAll("auth:*"); err == nil {
			a.Redis.Del(keys...)
		}
		a.l1.del("sources_enabled")
		a.l1.delPrefix("auth:")
		// 用户行缓存（见 usercache.go）：等级/开关/禁用变更后必须一并失效，
		// 否则鉴权命中缓存会继续用旧 level/relay/rpm 判定（缺陷 #3）。
		a.l1.delPrefix("user:")
	default:
		// "all"：按应用自己的**键前缀**精确失效，不再用 FlushDB。
		//
		// 历史缺陷：旧实现走 a.Redis.FlushDB()，清空的是整个 Redis DB——
		// 与其它应用共用同一 DB 时会把别人的键一起清掉；且 sources_enabled
		// 与若干缓存同时失效后，第一批请求全部回源，并发打到 PoolSize=24 的
		// MySQL，是典型的缓存击穿（审查 07 🟡21）。
		// 现在逐前缀删本应用的键，删完立刻把最贵的 sources_enabled 预热回 L1+Redis。
		a.delRedisPatterns("sources_enabled", "source_keys:*", "rate:source:*", "auth:*")
		a.l1.clear() // 进程内缓存（setting:*/price:*/user:*/abilities: 等）一并清
		a.warmSourcesCache()
	}
}

// delRedisPatterns 按前缀删 Redis 键（逐前缀 SCAN + DEL），是 FlushDB 的替代。
//
// 只删本应用明确拥有的前缀：Redis DB 可能被多个应用共用，FlushDB 的
// 「整个 DB」作用域会误伤他人数据。
func (a *App) delRedisPatterns(patterns ...string) {
	if a.Redis == nil {
		return
	}
	for _, p := range patterns {
		keys, err := a.Redis.ScanAll(p)
		if err != nil || len(keys) == 0 {
			continue
		}
		a.Redis.Del(keys...)
	}
}

// warmSourcesCache 清缓存后立即预热源列表，避免紧随其后的并发请求全部回源。
func (a *App) warmSourcesCache() {
	if a.DB == nil {
		return
	}
	_ = a.SourcesEnabled()
}

// ---------------------------------------------------------------- 通用 JSON 辅助

// jsonMap 把库里的 JSON 文本列解析为 map；失败返回空 map（与 PHP 的 ?? [] 语义一致）
func jsonMap(s string) map[string]string {
	out := map[string]string{}
	if s == "" {
		return out
	}
	var raw map[string]any
	if err := json.Unmarshal([]byte(s), &raw); err != nil {
		return out
	}
	for k, v := range raw {
		if sv, ok := v.(string); ok {
			out[k] = sv
		} else {
			out[k] = fmt.Sprint(v)
		}
	}
	return out
}

// jsonStrings 把 JSON 数组文本解析为 []string
func jsonStrings(s string) []string {
	var out []string
	if s == "" {
		return out
	}
	if err := json.Unmarshal([]byte(s), &out); err != nil {
		return nil
	}
	return out
}

// hasWildcard 判断数组里是否含 "*"
func hasWildcard(list []string) bool {
	for _, v := range list {
		if v == "*" {
			return true
		}
	}
	return false
}

// RepairStaleRateLimitKeys 启动时修复 TTL 缺失的限流计数键
//
// 历史背景：早期实现用「INCR 后再 EXPIRE」两条命令，两步之间中断会留下
// TTL=-1 的永久键。计数超过每分钟上限后，源会永久不可用，表现为
// 「某个模型一直 503，重启服务也无效」（因为状态在 Redis 里）。
//
// 修复策略：给 TTL=-1 的键补上 60 秒过期时间，让它们自然恢复。
// 不直接删除：如果确实在限流窗口内，删除等于放开限制。
func (a *App) RepairStaleRateLimitKeys() int {
	keys, err := a.Redis.ScanAll("rate:source:*")
	if err != nil {
		return 0
	}
	repaired := 0
	for _, k := range keys {
		if ttl, err := a.Redis.TTL(k); err == nil && ttl < 0 {
			if _, err := a.Redis.Expire(k, 60); err == nil {
				repaired++
			}
		}
	}
	return repaired
}

// JSONStrings 导出 jsonStrings 供 httpsrv 使用（解析 JSON 字符串数组）
func JSONStrings(s string) []string { return jsonStrings(s) }
