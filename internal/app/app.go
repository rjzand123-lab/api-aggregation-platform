// Package app 承载业务层：数据访问、缓存、权限、选源、计费。
//
// 设计原则（对齐 PHP 侧行为）：
//   - 缓存是 APCu(L1,进程内) + Redis(L2) + DB(L3) 三级；Go 侧没有 APCu，
//     用进程内 map 模拟 L1，语义等价（TTL 与 PHP 一致）。
//   - 所有写操作后必须调用 cache_clear，且清除范围必须与 PHP 侧一致，
//     否则会出现「停用了源但还在生效」这类问题（知识库有同类事故记录）。
package app

import (
	"aiapigo/internal/config"
	"aiapigo/internal/mydb"
	"aiapigo/internal/redisclient"
	"sync"
	"time"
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
				DBName:  cfg.DB.Name,
				Timeout: 8 * time.Second, PoolSize: 24,
			}),
			Redis: redisclient.Open(redisclient.Config{
				Host: cfg.Redis.Host, Port: cfg.Redis.Port,
				Prefix:  cfg.Redis.Prefix,
				Timeout: 2 * time.Second, PoolSize: 16,
			}),
			loc: loc,
			l1:  newTTLCache(),
		}
		// 表访问频率统计（只读旁路，见 tablestats.go）。
		//
		// 在 New 里注册而不是在后台页首次打开时懒注册：懒注册会漏掉
		// 「启动后到管理员打开统计页之前」的流量，而那恰恰可能是最热的时段。
		// 未注册时 mydb 侧零开销（一次 atomic.Load），所以常开无成本。
		EnableTableStats(a.DB)
		inst = a
	})
	return inst, err
}

// Get 取全局 App（必须先调用 New）
func Get() *App { return inst }

// Loc 站点时区
func (a *App) Loc() *time.Location { return a.loc }

// locOrUTC 站点时区，未设置时退回 UTC
//
// ## 为什么必须存在（2026-12-04 修复）
//
// time.ParseInLocation(fmt, s, nil) 与 t.In(nil) 都会 **panic**，不是返回零值。
// 而 a.loc 只在完整启动流程（app.go 的 New）里赋值；单测里直接构造
// &App{DB: pool} 就会留下 nil。
//
// 实测踩到：TestDeliverTopupOnlyBalance 走发货链路 →
// PayCreditBalance → billingApply → expireGrantBatchesInto → GrantBatches
// → ParseInLocation(..., nil) → panic，整个测试包崩掉。
//
// 同一个坑在 Now() 里已经修过一次（见上面的注释），但当时只兜了 Now，
// 其余 16 处直接读 a.loc 的地方仍然是裸的。修一处不如把「读时区」这件事
// 收敛成一个方法：任何新增代码写 a.locOrUTC() 就天然安全。
//
// 不用 Loc() 兜底是因为它是对外 API，语义是「站点时区是什么」，
// 把 nil 悄悄变成 UTC 会让「时区没配好」这个事实被藏起来。
func (a *App) locOrUTC() *time.Location {
	if a == nil || a.loc == nil {
		return time.UTC
	}
	return a.loc
}

// Now 站点本地时间
//
// 未设置时区时退回 UTC，而不是 panic。
// 2026-11-30 修复：time.Time.In(nil) 会 panic，
// 而 a.loc 只在完整启动流程里赋值；单测、安装向导早期、
// 以及任何「App 尚未初始化完」的路径都会踩到。
// Now 在请求路径上被大量调用（会话绑定、冷却、限流），
// 一次 panic 就是整个请求失败，所以这里必须兜底。
func (a *App) Now() time.Time {
	if a == nil || a.loc == nil {
		return time.Now().UTC()
	}
	return time.Now().In(a.loc)
}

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
