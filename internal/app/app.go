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
	"aiapigo/internal/risk"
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

	// billq 扣费/日志异步队列（有界 + 固定并发 + 退出 flush，见 billqueue.go）
	billq *billingQueue

	// qualityStrippedCount 本次请求被剥掉 reasoning_content 的消息数（质量诊断，仅记录）
	qualityStrippedCount int

	// 加密密钥（.keys/enc.key 派生的 32 字节），懒加载
	encKeyOnce sync.Once
	encKeyVal  []byte

	risk *risk.Analyzer

	// riskSess 会话级风险累积（有界 TTL 表，见 risk_session.go）
	riskSess     *sessionRiskTable
	riskSessOnce sync.Once

	// pendingLogColOK 请求日志的 pending_at 列是否已确认存在（见 logging_pending.go）
	//
	// 只增不减：列一旦建好，本进程生命周期内不会消失。用它把
	// information_schema 查询限制成「每进程一次」，避免拖慢热路径。
	pendingLogColOK bool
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
			loc:   loc,
			l1:    newTTLCache(defaultTTLCacheMax),
			billq: newBillingQueue(),
		}
		// 表访问频率统计（只读旁路，见 tablestats.go）。
		//
		// 这里只**注册钩子**，统计开关默认关闭（tableStats.on=false），
		// record 首行一次 atomic.Bool 就返回——不是"常开无成本"，而是
		// "默认关、打开后台统计页才付扫描成本"。钩子常注册是为了打开统计页
		// 那一刻无需再改 mydb 配置即可开始累计。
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
