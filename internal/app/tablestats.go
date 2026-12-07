// 数据表访问频率统计（只读，2026-12-06）。
//
// ## 为什么要在应用层自己数
//
// 数据库账号 api_yiqion_cn 没有 performance_schema 权限（实测 1142），
// 想用真实数据决定「先优化哪张表」只能自己统计。于是：
//
//	mydb 发 SQL 前回调 → 本文件提取表名 → 进程内计数 → 后台只读快照
//
// ## 记什么、不记什么
//
// 只记「表名 → 读取次数 / 写入次数」。**不记 SQL 原文、不记参数**：
// 参数里有密钥、有用户输入，记下来既是泄露面，也会让内存随流量膨胀。
// 提取不出表名的语句只累加一个 skipped 计数，用于判断提取器是否漏了写法。
//
// ## 性能（默认关闭）
//
// 统计是**默认关闭**的（tableStats.on=false）：钩子虽然注册，但 record 首行
// 只是一次 atomic.Bool 读就返回，不解析 SQL。后台统计页第一次打开时才
// 由 TableStatsSnapshot 置 true 开始累计（"打开统计页才付这份成本"）。
//
// 启用后每次 Query/Exec 的开销：
//   - 提取是一次 O(n) 字节扫描（n 封顶 maxSQLScan），无正则、无反射
//   - 计数先走 RWMutex 读锁，表已存在时不升级写锁；单表计数用原子加
//   - 跟踪表数封顶 maxTrackedTables，超出后新表不再登记（防止异常 SQL 撑爆 map）
//
// ## 不持久化
//
// 进程内存计数，重启清零。这是刻意的：它的用途是「这一轮部署里谁最热」，
// 落库反而会引入写放大与清理负担。
package app

import (
	"sort"
	"sync"
	"sync/atomic"

	"aiapigo/internal/mydb"
)

// TableStatRow 单表统计快照行（导出给后台只读路由用）
type TableStatRow struct {
	Table  string
	Reads  int64
	Writes int64
	Total  int64
}

// tableCounter 单表计数器。字段用原子操作读写，因此可以被读锁下的快照安全访问。
type tableCounter struct {
	name   string
	reads  int64
	writes int64
}

// maxTrackedTables 跟踪表数上限：表数量有界，防止异常/拼接 SQL 无限撑大 map。
const maxTrackedTables = 512

// tableStats 全量计数器。tables 的增删由 mu 保护，计数本身是原子的。
type tableStats struct {
	mu      sync.RWMutex
	tables  map[string]*tableCounter
	skipped int64       // 提取不出表名的语句数（诊断用，不记原文）
	on      atomic.Bool // 统计开关，默认 false（见文件头「性能（默认关闭）」）
}

// SetTableStatsEnabled 打开/关闭表访问统计。
//
// 默认关闭：生产常开时每条 SQL 都要多一次字节扫描，收益只在"决定优化哪张表"
// 这种低频排查场景，不值得让每个请求都付。后台统计页打开时自动打开（见
// TableStatsSnapshot），管理员需要时可显式调用。
func SetTableStatsEnabled(on bool) { tableStatsInst.on.Store(on) }

var tableStatsInst = &tableStats{tables: make(map[string]*tableCounter)}

// EnableTableStats 把表访问统计**钩子**挂到连接池上（不打开统计开关）。
//
// 幂等：钩子就是同一个函数值，重复注册只是覆盖成同一个值（一次原子写）。
// 之所以不做 sync.Once：App 在测试里会被多次构造、池也会被多次创建，
// 一次性注册会让后建的池静默不计——统计是旁路，不该有「先到先得」的隐式状态。
func EnableTableStats(db *mydb.Pool) {
	if db == nil {
		return
	}
	db.SetStatsHook(tableStatsInst.record)
}

// record mydb 的语句观察回调：提取表名后计数。
//
// 任何提取异常都只是「不计」，绝不向调用方返回错误——统计是旁路。
func (t *tableStats) record(sql string, write bool) {
	// 开关关闭时只付一次原子读，不解析 SQL（生产默认路径）。
	if !t.on.Load() {
		return
	}
	if forEachTable(sql, write, t) == 0 {
		atomic.AddInt64(&t.skipped, 1)
	}
}

// hit 实现 tableSink：给一张表的一次访问计数。
//
// 快路径（表已存在）只拿读锁，计数本身是原子加；只有出现新表时才升级写锁插入。
// 运行一段时间后几乎全部命中快路径，热路径上没有写锁竞争。
func (t *tableStats) hit(name string, write bool) {
	t.mu.RLock()
	c := t.tables[name]
	t.mu.RUnlock()
	if c == nil {
		t.mu.Lock()
		c = t.tables[name]
		if c == nil {
			if len(t.tables) >= maxTrackedTables {
				t.mu.Unlock()
				return // 超出跟踪上限：新表不再登记（诊断统计不需要无限表）
			}
			c = &tableCounter{name: name}
			t.tables[name] = c
		}
		t.mu.Unlock()
	}
	if write {
		atomic.AddInt64(&c.writes, 1)
	} else {
		atomic.AddInt64(&c.reads, 1)
	}
}

// snapshot 取一份快照，按读次数降序（同读次数按写次数、表名兜底，保证顺序稳定）
func (t *tableStats) snapshot() []TableStatRow {
	t.mu.RLock()
	out := make([]TableStatRow, 0, len(t.tables))
	for _, c := range t.tables {
		r := atomic.LoadInt64(&c.reads)
		w := atomic.LoadInt64(&c.writes)
		out = append(out, TableStatRow{Table: c.name, Reads: r, Writes: w, Total: r + w})
	}
	t.mu.RUnlock()

	sort.Slice(out, func(i, j int) bool {
		if out[i].Reads != out[j].Reads {
			return out[i].Reads > out[j].Reads
		}
		if out[i].Writes != out[j].Writes {
			return out[i].Writes > out[j].Writes
		}
		return out[i].Table < out[j].Table
	})
	return out
}

// TableStatsSnapshot 返回按读次数排序的表访问统计（只读，无副作用）。
//
// 顺带兜底注册钩子：即便启动流程没显式调用 EnableTableStats，
// 第一次打开后台统计页也会挂上，从那一刻开始累计（此前的不计入）。
func (a *App) TableStatsSnapshot() []TableStatRow {
	if a != nil {
		EnableTableStats(a.DB)
		// 后台统计页打开时才打开开关：从这一刻开始累计（此前的不计入）。
		tableStatsInst.on.Store(true)
	}
	return tableStatsInst.snapshot()
}

// TableStatsSkipped 返回提取失败（未计入任何表）的语句数，用于评估提取器覆盖率
func TableStatsSkipped() int64 { return atomic.LoadInt64(&tableStatsInst.skipped) }
