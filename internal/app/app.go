// Package app 承载业务层：数据访问、缓存、权限、选源、计费。
// 详细决策记录已移入知识库与提交说明。
package app

import (
	"aiapigo/internal/app/billingv2"
	"aiapigo/internal/app/tokenplan"
	"aiapigo/internal/config"
	"aiapigo/internal/mydb"
	"aiapigo/internal/redisclient"
	"aiapigo/internal/risk"
	"encoding/json"
	"fmt"
	"sync"
	"time"
)

// App 全局运行时
type App struct {
	schemaTarget string
	Cluster      bool
	Cfg          *config.Config
	DB           *mydb.Pool
	Redis        *redisclient.Pool

	loc             *time.Location
	settingsMu      sync.Mutex
	settingsVersion string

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

	// requestIDColOK 请求日志 request_id 列是否已确认存在（见 logging_requestid_column.go）
	requestIDColOK bool

	// 阶段 6：新账本存储 / 套餐域存储与服务（惰性构造，见 billingv2_adapter.go）
	bv2Store *billingv2.Store
	tpStore  tokenplan.Store
	tpSvc    *tokenplan.Service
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
				Timeout: time.Duration(poolSize("AIAPIGO_DB_TIMEOUT", 8)) * time.Second, PoolSize: poolSize("AIAPIGO_DB_POOL", 24),
			}),
			Redis: redisclient.Open(redisclient.Config{
				Host: cfg.Redis.Host, Port: cfg.Redis.Port,
				Prefix:  cfg.Redis.Prefix,
				Timeout: 2 * time.Second, PoolSize: poolSize("AIAPIGO_REDIS_POOL", 16),
			}),
			loc:   loc,
			l1:    newTTLCache(defaultTTLCacheMax),
			billq: newBillingQueue(),
		}
		// 表访问频率统计（只读旁路，见 tablestats.go）。
		// 详细决策记录已移入知识库与提交说明。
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
// 详细决策记录已移入知识库与提交说明。
func (a *App) locOrUTC() *time.Location {
	if a == nil || a.loc == nil {
		return time.UTC
	}
	return a.loc
}

// Now 站点本地时间
// 详细决策记录已移入知识库与提交说明。
func (a *App) Now() time.Time {
	if a == nil || a.loc == nil {
		return time.Now().UTC()
	}
	return time.Now().In(a.loc)
}

// ---- 合并自 app_part2.go ----

// 本文件由 app.go 按职责拆分而来（原文件超 200 行硬上限）。

// CacheClear 清除缓存：sources = 源变更, keys = 密钥变更, all = 全部
// 必须与 PHP 侧 common/redis.php cache_clear 的清键范围一致。
func (a *App) CacheClear(kind string) {
	defer a.NotifyCacheChange()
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
		// 详细决策记录已移入知识库与提交说明。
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
// 详细决策记录已移入知识库与提交说明。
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
