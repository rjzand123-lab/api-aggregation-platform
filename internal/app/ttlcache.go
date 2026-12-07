// 进程内 L1 缓存（模拟 PHP 的 APCu）。
//
// ## 为什么要容量上限（2026-12-07 审查 #2）
//
// 早期实现只被动删除「被 get 到且已过期」的项，没有容量上限、没有清扫。
// 而 auth:<hash> 这类键由客户端提交的 Authorization 头直接决定——
// 任何人发随机 Bearer 就会写一条负缓存，过期后无人 get 到就永不释放，
// 内存随伪 key 数量单调增长（慢速 OOM）。
//
// 现在：set 时超过上限就随机驱逐一批（近似淘汰），并周期性清扫过期项。
// 缓存只是加速层：淘汰/过期后回源（Redis/DB）即可，不影响正确性。
package app

import (
	"sync"
	"time"
)

// defaultTTLCacheMax 默认容量上限。单条约 150~200 字节，5 万条约 10MB，
// 把「伪 key 打爆内存」从无界压到有界。
const defaultTTLCacheMax = 50000

type ttlCache struct {
	mu        sync.RWMutex
	data      map[string]ttlItem
	max       int
	lastSweep time.Time
}

type ttlItem struct {
	val any
	exp time.Time
}

// newTTLCache 构造 L1 缓存。max 可选（缺省用 defaultTTLCacheMax），
// 保持 old newTTLCache() 调用点兼容。
func newTTLCache(max ...int) *ttlCache {
	m := defaultTTLCacheMax
	if len(max) > 0 && max[0] > 0 {
		m = max[0]
	}
	return &ttlCache{data: make(map[string]ttlItem), max: m}
}

func (c *ttlCache) get(key string) (any, bool) {
	c.mu.RLock()
	it, ok := c.data[key]
	c.mu.RUnlock()
	if !ok {
		return nil, false
	}
	if time.Now().After(it.exp) {
		c.mu.Lock()
		delete(c.data, key)
		c.mu.Unlock()
		return nil, false
	}
	return it.val, true
}

func (c *ttlCache) set(key string, val any, ttl time.Duration) {
	now := time.Now()
	c.mu.Lock()
	// 周期性清扫过期项：过期项不会被 get 到，只有靠这里回收，
	// 否则它们会一直占着容量。每分钟最多一次，n 有上限（见 max）。
	if now.Sub(c.lastSweep) >= time.Minute {
		c.lastSweep = now
		for k, it := range c.data {
			if now.After(it.exp) {
				delete(c.data, k)
			}
		}
	}
	// 容量上限：新增键且已满时随机驱逐约 1/8（Go map 迭代序随机），
	// 让淘汰均摊到每次 set 上是 O(1)。
	if c.max > 0 && len(c.data) >= c.max {
		if _, exists := c.data[key]; !exists {
			n := c.max / 8
			if n < 1 {
				n = 1
			}
			for k := range c.data {
				delete(c.data, k)
				n--
				if n <= 0 {
					break
				}
			}
		}
	}
	c.data[key] = ttlItem{val: val, exp: now.Add(ttl)}
	c.mu.Unlock()
}

// neg 缓存「负结果」（无效密钥），与 PHP 的 apcu_store(key, null) 对齐
func (c *ttlCache) setNeg(key string, ttl time.Duration) {
	c.set(key, negSentinel{}, ttl)
}

func (c *ttlCache) del(key string) {
	c.mu.Lock()
	delete(c.data, key)
	c.mu.Unlock()
}

func (c *ttlCache) delPrefix(prefix string) {
	c.mu.Lock()
	for k := range c.data {
		if len(k) >= len(prefix) && k[:len(prefix)] == prefix {
			delete(c.data, k)
		}
	}
	c.mu.Unlock()
}

func (c *ttlCache) clear() {
	c.mu.Lock()
	c.data = make(map[string]ttlItem)
	c.mu.Unlock()
}

// negSentinel 表示「缓存了否定结果」
type negSentinel struct{}
