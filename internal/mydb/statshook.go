// 语句统计钩子：让上层（internal/app/tablestats.go）能看到「这条 SQL 是什么」。
//
// ## 为什么要有这层
//
// 数据库账号 api_yiqion_cn 没有 performance_schema 权限（实测 1142），
// 想按表统计访问频率只能由应用层自己做。但统计逻辑不该长在 mydb 里：
// 这是零依赖协议层，认识 SQL 语义会把它变成业务模块。
//
// 于是这里只做一件事——在真正发 SQL 的位置把语句原文递出去，
// 分类（读/写、哪张表）交给注册方。Pool 没有注册钩子时 zero 开销：
// 一次 nil 判断，且三个方法的行为与以前逐字节一致（签名/返回类型都没动）。
//
// ## 边界
//
//   - 协议内部语句（START TRANSACTION / COMMIT / ROLLBACK）不回调：
//     它们不是表访问，统计它们只会污染数据。SET NAMES 走 Conn 层，不经过这里。
//   - 钩子抛 panic 会被吞掉：统计是旁路，绝不能因为它把业务查询带崩。
//   - 钩子在 SQL **发出之前**调用（连接已取到），因此计数与「尝试访问」等价，
//     失败语句也计入——这正是「频率」想要的语义。
package mydb

// StatsHook 语句观察回调。sql 是已展开占位符的最终语句，
// 调用方只能读，不得保存引用（内存复用，下次调用即失效）。
type StatsHook func(sql string, write bool)

// 语句类别（回调第二参数用 bool，这里只给调用方读代码时对照）
//
//	write=false  读：Query / QueryRow / Tx.Query / Tx.QueryRow
//	write=true   写：Exec / Tx.Exec（含事务内写）
//
// 为什么不带 error：钩子在语句发出前调用，此时还没有结果。
// 需要「成功/失败」维度就自己在上层用返回值统计，别改这里的签名
// （改签名等于让每个调用点都要多传一个参数，破坏「零侵入」）。

// SetStatsHook 注册语句观察钩子（传 nil 关闭）。并发调用安全。
//
// 只在启动期调用一次（app.New 里注册），但用原子操作保护，
// 热路径上是一次 atomic.Load，不引入锁。
func (p *Pool) SetStatsHook(h StatsHook) {
	p.stats.Store(h)
}

// noteTxSQL 事务内语句的统计回调。Tx 可能由调用方手工构造（p 为 nil），
// 此时跳过而不是 panic。
func noteTxSQL(t *Tx, sql string, write bool) {
	if t == nil || t.p == nil {
		return
	}
	t.p.noteSQL(sql, write)
}

// noteSQL 把语句递给钩子。hook 为 nil（未注册）时只做一次原子读就返回。
func (p *Pool) noteSQL(sql string, write bool) {
	h, _ := p.stats.Load().(StatsHook)
	if h == nil {
		return
	}
	defer func() { _ = recover() }() // 旁路逻辑 panic 不许影响主流程
	h(sql, write)
}
