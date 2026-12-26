// 阶段 7 T7.7：API Key 并发上限（进程内计数）。
//
// 为什么是进程内计数而不是 Redis：阶段 7 的范围写死「单实例先做内存」，
// 多实例共享状态排到阶段 10。进程内计数的语义因此是「本实例上该 Key
// 同时在飞的请求数」，多实例部署时每台各管各的（上限被放大 N 倍）。

//
// 为什么用「原子 CAS 计数」而不是 Go 的 chan 信号量：需求写的是
// 「内存信号量」，chan 也能实现，但 chan 的容量必须在第一次 Acquire 时
// 确定，而上限来自 client_keys.max_concurrent 的在线值（管理员随时改）。
// 用 CAS 计数后上限每次现读，改完下一毫秒就生效；并发语义仍等价于

// 信号量：Acquire 成功即持有 1 个名额，请求结束 release。
//
// 键语义：conc:key:<id> —— 与 rpm:key:<id> 同一血脉，便于排查时一眼对上。
//
// 无泄漏怎么保证：调用点一律 defer release()；release 幂等（重复调用只减

// 一次）；「超限被拒」时返回无操作 release，调用方不用分叉判断。
// ConcurrencyInUse 供管理端与测试断言「请求结束后归零」。

package app

import (
	"sync"
	"sync/atomic"
)

// CodeConcurrencyLimit 并发上限 429 的对外 error.type（§4.2 第 6 步）
const CodeConcurrencyLimit = "concurrency_limit_exceeded"

// concurrencyKey 该 Key 的并发计数键（阶段 7 T7.7 约定语义）
func concurrencyKey(keyID int) string {
	return "conc:key:" + Itoa(keyID)
}

// concurrencySlot 单个键的计数槽（map 里存指针，避免每次取地址的额外分配）
type concurrencySlot struct {
	inuse atomic.Int64
}

// concurrencyLimitOf 该 Client 的并发上限（client_keys.max_concurrent；0 = 不限）
//
// 鉴权时 client_keys 整行已随 SELECT * 取回（见 auth.go），这里不再查库：
// 上限是一个「改完要立刻生效」的值，查库会让每个 /v1 请求多一次主键查询。
func concurrencyLimitOf(c *Client) int {
	if c == nil || c.Key == nil {
		return 0
	}
	if n := intOf(c.Key, "max_concurrent"); n > 0 {
		return n
	}
	return 0
}

// ConcurrencyInUse 该 Key 当前在飞请求数（只读，给管理端/测试用）
func (a *App) ConcurrencyInUse(keyID int) int64 {
	if keyID <= 0 {
		return 0
	}
	concMu.Lock()
	slot := concSlots[keyID]
	concMu.Unlock()
	if slot == nil {
		return 0
	}
	return slot.inuse.Load()
}

// ConcurrencyLimitOf 该 Client 的并发上限（client_keys.max_concurrent；0 = 不限）
//
// 导出给 httpsrv 的 v1ConcurrencyGate 用（写拒绝文案、判是否要占用）。
func (a *App) ConcurrencyLimitOf(c *Client) int { return concurrencyLimitOf(c) }

// Acquire 按 Client 的 max_concurrent 尝试占用一个并发名额。
//
// 返回 (释放函数, 是否成功)。上限 <= 0 视为不限：返回无操作 release，
// 调用方可以无条件 `defer release()`，不用分叉判断。
func (a *App) Acquire(c *Client) (release func(), ok bool) {
	return a.AcquireKey(c, concurrencyLimitOf(c))
}

// AcquireKey 按显式上限占用并发名额（调用方已知道上限时用；测试直接用这个）。
//
// 把「上限来源」与「名额占用」拆开：上限取值可能要查库/看角色，而名额
// 占用是纯内存操作——拆开后单测可以完全不碰数据库。
func (a *App) AcquireKey(c *Client, limit int) (release func(), ok bool) {
	if c == nil || c.KeyID <= 0 || limit <= 0 {
		return noopRelease, true // 不限并发
	}
	slot := concSlotFor(c.KeyID)
	if !atomicSlotTryAcquire(slot, limit) {
		return noopRelease, false
	}
	globalConcActive.Add(1)
	// 释放闭包捕获槽位指针：并发请求各自 defer 自己的 release，
	// 不能再用 c.KeyID 去 map 里找（请求结束前槽位一定在，但少一次查找）。
	var released atomic.Bool
	return func() {
		if released.Swap(true) {
			return // 幂等：重复 defer / 误调两次都只减一次，不会把计数减成负数
		}
		slot.inuse.Add(-1)
		globalConcActive.Add(-1)
	}, true
}

// noopRelease 无操作的释放函数（不限并发 / 被拒绝时返回）
func noopRelease() {}

// concSlotFor 取（必要时登记）该 Key 的计数槽
func concSlotFor(keyID int) *concurrencySlot {
	concMu.Lock()
	defer concMu.Unlock()
	if concSlots == nil {
		concSlots = make(map[int]*concurrencySlot)
	}
	if s := concSlots[keyID]; s != nil {
		return s
	}
	s := &concurrencySlot{}
	concSlots[keyID] = s
	return s
}

// atomicSlotTryAcquire 原子地尝试占用一个名额（上限现读）
//
// 为什么用 CAS 循环而不是「先 Add 再判断、超了再 Add(-1)」：后者在并发下
// 会短暂超过上限（A 加完看到超了还没减回去，B 也已经加进来，两个请求
// 同时判定超限并都回 429，而实际只该拒一个），且三步之间若 panic，

// 名额永久泄漏。CAS 把「读当前值 → 判上限 → 写回 +1」合成一步，
// 超限时**不改计数**。

func atomicSlotTryAcquire(slot *concurrencySlot, limit int) bool {
	for {
		cur := slot.inuse.Load()
		if cur >= int64(limit) {
			return false
		}
		if slot.inuse.CompareAndSwap(cur, cur+1) {
			return true
		}
	}
}

var (
	// concMu 只保护 concSlots 这层 map 结构，计数本身走原子操作
	concMu sync.Mutex
	// concSlots 进程内各 Key 的并发计数槽
	concSlots map[int]*concurrencySlot
	// globalConcActive 本实例在飞请求总数（所有受限 Key 之和），阶段 8 T8.7 并发采样用
	globalConcActive atomic.Int64
)

// ResetConcurrency 清空进程内全部并发计数（仅供测试做隔离；不暴露路由）
//
// 生产上不该调用：正在飞的请求各自持有 release，清空会让它们在结束时
// 把计数减成负数。只给单测用。
func ResetConcurrency() {
	concMu.Lock()
	concSlots = nil
	concMu.Unlock()
}
