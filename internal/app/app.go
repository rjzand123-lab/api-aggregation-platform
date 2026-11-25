// Package app 承载业务层：数据访问、缓存、权限、选源、计费。
//
// 设计原则（对齐 PHP 侧行为）：
//   - 缓存是 APCu(L1,进程内) + Redis(L2) + DB(L3) 三级；Go 侧没有 APCu，
//     用进程内 map 模拟 L1，语义等价（TTL 与 PHP 一致）。
//   - 所有写操作后必须调用 cache_clear，且清除范围必须与 PHP 侧一致，
//     否则会出现「停用了源但还在生效」这类问题（知识库有同类事故记录）。
package app

import (
	"sync"
	"time"
	"aiapigo/internal/config"
	"aiapigo/internal/mydb"
	"aiapigo/internal/redisclient"
)

// App 全局运行时
type App struct {
	Cfg   *config.Config
	DB    *mydb.Pool
	Redis *redisclient.Pool

	loc *time.Location

	// L1 进程内缓存（模拟 APCu）
	l1 *ttlCache

	// qualityStrippedCount 本次请求被剥掉 reasoning_content 的消息数（质量诊断，仅记录）
	qualityStrippedCount int

	// 加密密钥（.keys/enc.key 派生的 32 字节），懒加载
	encKeyOnce sync.Once
	encKeyVal  []byte
}

var (
	inst *App
	once sync.Once
)

// New 初始化全局 App
func New(root string) (*App, error) {
	var err error
	once.Do(func() {
		var cfg *config.Config
		cfg, err = config.Load(root)
		if err != nil {
			return
		}
		loc, e := time.LoadLocation(cfg.Timezone)
		if e != nil {
			loc = time.FixedZone("CST", 8*3600)
		}
		a := &App{
			Cfg: cfg,
			DB: mydb.Open(mydb.Config{
				Host: cfg.DB.Host, Port: cfg.DB.Port,
				User: cfg.DB.User, Pass: cfg.DB.Pass,
				DBName: cfg.DB.Name,
				Timeout: 8 * time.Second, PoolSize: 24,
			}),
			Redis: redisclient.Open(redisclient.Config{
				Host: cfg.Redis.Host, Port: cfg.Redis.Port,
				Prefix: cfg.Redis.Prefix,
				Timeout: 2 * time.Second, PoolSize: 16,
			}),
			loc: loc,
			l1:  newTTLCache(),
		}
		inst = a
	})
	return inst, err
}

// Get 取全局 App（必须先调用 New）
func Get() *App { return inst }

// Loc 站点时区
func (a *App) Loc() *time.Location { return a.loc }

// Now 站点本地时间
func (a *App) Now() time.Time { return time.Now().In(a.loc) }

// ---------------------------------------------------------------- L1 缓存

type ttlCache struct {
	mu   sync.RWMutex
	data map[string]ttlItem
}

type ttlItem struct {
	val any
	exp time.Time
}

func newTTLCache() *ttlCache { return &ttlCache{data: make(map[string]ttlItem)} }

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
	c.mu.Lock()
	c.data[key] = ttlItem{val: val, exp: time.Now().Add(ttl)}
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

// ---------------------------------------------------------------- 缓存清除
