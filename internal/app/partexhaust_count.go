// 「切换用尽口径能多放行多少」的统计（2026-12-06）。
//
// ## 需求与判据
//
// 需求方要先看数据再决定是否从 AnyPart 切到 Total。要回答的问题是：
//
//	如果切到 PolicyTotal，会有多少调用本来被停掉、实际能继续跑？
//
// 判据（实现见 usergrant/grant_exhaust_count.go）：
//
//	某分项已耗尽 且 三项等价总量仍有余额
//
// 满足它的每一次扣减，在 AnyPart 下必然算用尽、在 Total 下必然不算。
// 所以计数就是「能多放行的调用次数」的精确值，不是估算。
//
// ## 为什么用「内存计数 + 每分钟落库」而不是复用 usage_daily
//
// 逐条比过三种落点：
//
//	① 复用 usage_daily  → 不行。它的主键是（day, user, source），
//	   写一行就要占一个业务维度；而本指标是**全局单一计数器**，
//	   既不属于某个源，也不该在源维度报表里多出一行。塞进去会污染
//	   仪表盘的 SUM 口径（每个 token 汇总都会被多加一份）。
//	② 复用 usage_totals → 不行。那是 BIGINT 单行累计 token 量，
//	   语义是「全站跑了多少 token」，往里加「次数」会直接算错总量。
//	③ 新建一张表       → 只有这一项指标，为它建表 + 迁移 + 索引 + 清理
//	   规则，成本远大于收益，且需求方明确要求「不要新建表」。
//
// 所以走项目已有的「进程内计数 + 调度器批量落库」范式（同 usagedaily.go
// 的分钟桶）：热路径只做一次原子加，零查库、零网络往返。
//
// ## 落点是 settings 表，不是新表
//
// 累计值写 settings.part_exhaust_policy_count（key-value 表本来就是
// 「少量全局配置与运行标记」的家）。**读改写放在 Go 侧，不在 SQL 里累加**：
// settings 是管理员能直接改的通用 key-value 表，值可能是 '' 或 'abc'，
// 而 SQL 里 CAST 脏值会整条语句报错（详见 flushPartExhaustDivergence 的注释）。
//
// 两个键分开存、语义互补：
//
//	part_exhaust_policy_count   累计分歧次数（切换后能多放行多少）
//	part_exhaust_policy_since   本次口径生效起点（这个数从什么时候开始数）
//
// 没有 since 时累计值无从解读：管理员切过一次口径再切回来，旧计数混在
// 里面会让「切换后能多放行多少」变成两个时期的混合数。
package app

import (
	"log"
	"sync/atomic"

	"aiapigo/internal/app/usergrant"
)

// SettingKeyPartExhaustCount 累计口径分歧次数的 settings 键
//
// 与口径本身（part_exhaust_policy）分开存：一个是**决策依据**，
// 一个是**运行事实**。混在一个键里会让「读配置」与「读计数」互相污染。
const SettingKeyPartExhaustCount = "part_exhaust_policy_count"

// SettingKeyPartExhaustSince 本次口径生效起点（站点时区 YYYY-MM-DD HH:MM:SS）
const SettingKeyPartExhaustSince = "part_exhaust_policy_since"

// partExhaustDiverge 进程内累计的分歧次数（热路径只碰它）
//
// 用原子而不是 sync.Mutex：写入发生在每次扣减后，是热路径；
// 读取只在调度器落库时发生，频率极低。原子加在这里是最便宜的方案。
var partExhaustDiverge atomic.Int64

// notePartExhaustDivergence 记录一次口径分歧（由分项扣减路径调用）
//
// ## 为什么不管当前口径是什么都记
//
// 已经切到 Total 之后，这个计数自然停止增长（判据在 AnyPart 语义下
// 才成立），不需要额外判断。反过来，若这里加「只在 AnyPart 时才记」，
// 就会出现「切过去之后计数冻结但看不出来为什么」的困惑；
// 靠判据本身收敛更简单，也不会因为配置同步延迟一分钟而多记。
func (a *App) notePartExhaustDivergence(n int) {
	if n <= 0 {
		return
	}
	partExhaustDiverge.Add(int64(n))
}

// PartExhaustDivergence 进程内尚未落库的分歧次数（诊断/测试用）
func PartExhaustDivergence() int64 { return partExhaustDiverge.Load() }

// flushPartExhaustDivergence 把累计分歧次数落库（调度器每分钟一次）
//
// ## 为什么先 Swap 再写库
//
// 先读后减会让「读与减之间新来的计数」丢失（竞态）。Swap(0) 是原子取走，
// 取走的量随后写库；写失败时再加回去（Add），下一轮重试 —— 顺序反过来
// （先写库成功再清零）则会在写库与清零之间崩溃时**重复累加**同一批计数。
//
// 取走再写库的唯一代价是：写库失败期间计数暂存在内存里，进程崩溃会丢。
// 这是刻意的取舍 —— 统计指标丢一点可以接受，重复累加会让「切换后能多
// 放行多少」虚高，而虚高正是这份数据最容易误导人的方向。
func (a *App) flushPartExhaustDivergence() {
	n := partExhaustDiverge.Swap(0)
	if n <= 0 {
		return
	}
	if a.DB == nil {
		partExhaustDiverge.Add(n) // 没库可写：放回去，等 DB 就绪
		return
	}
	// 先读再写，**不用 SQL 侧的累加**（2026-12-06 主代理实库验证后改）。
	//
	// ## 为什么不能用 ON DUPLICATE KEY UPDATE 里的 CAST 累加
	//
	// 原实现是：
	//
	//	INSERT INTO settings (skey, svalue) VALUES (?, ?)
	//	ON DUPLICATE KEY UPDATE svalue = CAST(CAST(svalue AS SIGNED) + ? AS CHAR)
	//
	// 实测（MySQL 5.7 严格模式，主代理在真库上跑过）：
	//
	//	键不存在      → 5     ✓
	//	再累加        → 10    ✓
	//	值为 ''       → ERROR 1292 (22007) Truncated incorrect INTEGER value: ''
	//	值为 'abc'    → ERROR 1292 (22007) Truncated incorrect INTEGER value: 'abc'
	//
	// 注意这不是「写进去一个怪值」，而是**整条 SQL 报错**。后果是自锁死循环：
	// 每轮 Swap 取走计数 → 写失败 → Add 回去 → 下一轮同样失败 → 每轮一条日志，
	// 而 settings 里那个脏值永远不会被修复，后台读数永远是 0 或脏值。
	//
	// ## 为什么选「Go 侧先读再累加」而不是 SQL 里兜 NULLIF/REGEXP
	//
	//	① 脏值会被**自动修复**成合法数字，而不是被 NULLIF 兜成 0 再继续累加
	//	② 逻辑在 Go 侧可单测（SQL 方案只能靠实库验证，且 REGEXP 跨版本行为有差异）
	//	③ 代价只是每分钟多一次读 + 一次写，与「每分钟一次落库」的频率相比可忽略
	//
	// 读走 SettingGet（5s 缓存），写走 SettingPut（写后立即失效 L1）。
	cur := parseLooseInt64(a.SettingGet(SettingKeyPartExhaustCount, "0"))
	next := addClampNonNeg(cur, n)
	if err := a.SettingPut(SettingKeyPartExhaustCount, itoa64(next)); err != nil {
		partExhaustDiverge.Add(n) // 写失败放回，下一轮重试
		log.Printf("[grant-policy] 口径分歧计数落库失败（%d 次暂存内存，下轮重试）: %v", n, err)
		return
	}
	// 缓存失效由 SettingPut 内部完成（写后 del "setting:<key>"），
	// 这里不再手动 del：两处都写会让「谁负责失效」变成两处约定，
	// 将来改其中一处就会漏。SettingPut 是唯一写入口，失效也只该它管。
	log.Printf("[grant-policy] 口径分歧计数 +%d 已落库（%d → %d，见 settings.%s）",
		n, cur, next, SettingKeyPartExhaustCount)
}

// PartExhaustStats 后台展示用的口径统计快照
//
// count 是「累计到上一分钟」的值（进程内未落库的部分另给 pending），
// 两者相加才是此刻的完整数。分开返回是为了让管理员能看出「调度器是否
// 还在正常工作」—— pending 长期很大说明落库一直在失败。
func (a *App) PartExhaustStats() map[string]any {
	saved := int64(0)
	if v := a.SettingGet(SettingKeyPartExhaustCount, "0"); v != "" {
		saved = parseLooseInt64(v)
	}
	policy := a.PartExhaustPolicy()
	return map[string]any{
		"policy":  int(policy),
		"name":    usergrant.PolicyName(policy),
		"default": int(usergrant.DefaultPartExhaustPolicy),
		"count":   saved,
		"pending": PartExhaustDivergence(),
		"since":   a.SettingGet(SettingKeyPartExhaustSince, ""),
	}
}
