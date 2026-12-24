// 模型注册中心缓存层：绑定/能力走 L1(5s)+Redis(60s)，键名前缀 mc: 与旧键区分。
package app

import (
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"strings"
	"time"
)

const (
	mcBindingsL1TTL    = 5 * time.Second
	mcBindingsRedisTTL = 60
	mcCapL1TTL         = 5 * time.Second
	mcCapRedisTTL      = 60
)

// mcBindingsCacheKey 渠道绑定缓存键
func mcBindingsCacheKey(channelID int) string {
	return "mc:bindings:" + Itoa(channelID)
}

// mcCapCacheKey 渠道×上游模型能力缓存键（mc:cap:<channel>:<hash>）
func mcCapCacheKey(channelID int, upstreamModel string) string {
	sum := sha1.Sum([]byte(strings.ToLower(strings.TrimSpace(upstreamModel))))
	return "mc:cap:" + Itoa(channelID) + ":" + hex.EncodeToString(sum[:])
}

// capCacheEntry 能力缓存值；Found=false 表示查过但未命中（负缓存）。
type capCacheEntry struct {
	Found bool             `json:"found"`
	Cap   *ModelCapability `json:"cap,omitempty"`
}

// mcCacheGetBindings 先 L1 再 Redis；命中回写 L1。任何失败都当未命中，绝不影响查库。
func mcCacheGetBindings(a *App, channelID int) ([]ModelBinding, bool) {
	key := mcBindingsCacheKey(channelID)
	if a.l1 != nil {
		if v, ok := a.l1.get(key); ok {
			if list, ok := v.([]ModelBinding); ok {
				return list, true
			}
		}
	}
	if a.Redis != nil {
		if raw, err := a.Redis.Get(key); err == nil && raw != "" {
			var list []ModelBinding
			if json.Unmarshal([]byte(raw), &list) == nil {
				if a.l1 != nil {
					a.l1.set(key, list, mcBindingsL1TTL)
				}
				return list, true
			}
		}
	}
	return nil, false
}

// mcCacheSetBindings 写 L1 与 Redis；写失败忽略（缓存只是加速层）。
func mcCacheSetBindings(a *App, channelID int, list []ModelBinding) {
	if list == nil {
		list = []ModelBinding{}
	}
	key := mcBindingsCacheKey(channelID)
	if a.l1 != nil {
		a.l1.set(key, list, mcBindingsL1TTL)
	}
	if a.Redis != nil {
		if b, err := json.Marshal(list); err == nil {
			_ = a.Redis.SetEX(key, mcBindingsRedisTTL, string(b))
		}
	}
}

// mcCacheGetCap 读能力缓存；负缓存也返回 ok=true 且 Found=false。
func mcCacheGetCap(a *App, channelID int, upstreamModel string) (capCacheEntry, bool) {
	key := mcCapCacheKey(channelID, upstreamModel)
	if a.l1 != nil {
		if v, ok := a.l1.get(key); ok {
			if e, ok := v.(capCacheEntry); ok {
				return e, true
			}
		}
	}
	if a.Redis != nil {
		if raw, err := a.Redis.Get(key); err == nil && raw != "" {
			var e capCacheEntry
			if json.Unmarshal([]byte(raw), &e) == nil {
				if a.l1 != nil {
					a.l1.set(key, e, mcCapL1TTL)
				}
				return e, true
			}
		}
	}
	return capCacheEntry{}, false
}

// mcCacheSetCap 写能力缓存。
func mcCacheSetCap(a *App, channelID int, upstreamModel string, e capCacheEntry) {
	key := mcCapCacheKey(channelID, upstreamModel)
	if a.l1 != nil {
		a.l1.set(key, e, mcCapL1TTL)
	}
	if a.Redis != nil {
		if b, err := json.Marshal(e); err == nil {
			_ = a.Redis.SetEX(key, mcCapRedisTTL, string(b))
		}
	}
}

// mcInvalidateCap 清某渠道×上游模型的能力缓存（快照写入后调用）。
func mcInvalidateCap(a *App, channelID int, upstreamModel string) {
	key := mcCapCacheKey(channelID, upstreamModel)
	if a.l1 != nil {
		a.l1.del(key)
	}
	if a.Redis != nil {
		_, _ = a.Redis.Del(key)
	}
}

// mcClearBindingsCache 清某渠道（或全部，channelID<=0）绑定缓存；保存/删除绑定后调用。
func mcClearBindingsCache(a *App, channelID int) {
	if a.l1 != nil {
		if channelID > 0 {
			a.l1.del(mcBindingsCacheKey(channelID))
		} else {
			a.l1.delPrefix("mc:")
		}
	}
	if a.Redis == nil {
		return
	}
	if channelID > 0 {
		_, _ = a.Redis.Del(mcBindingsCacheKey(channelID))
		return
	}
	if keys, err := a.Redis.ScanAll("mc:bindings:*"); err == nil && len(keys) > 0 {
		_, _ = a.Redis.Del(keys...)
	}
}
