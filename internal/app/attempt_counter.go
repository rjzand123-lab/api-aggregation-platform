// 上游尝试计数钩子（2026-11-30 修复 P0-4）
//
// ## 问题
//
// 当时 quality.go 定义过 QualityBag.Attempt()，但全仓库**从未调用**
// （该死函数已于 2026-12-07 全仓审查删除，删除前的证据就是下面这条 grep）：
//
//	$ grep -rn "\.Attempt()" --include=*.go .
//	（空）
//
// 且 attempt()（failover_part5.go:49）的签名不接收 QualityBag，
// 冻结的调用链上没有任何地方能把「这次又打了一次上游」写进诊断袋。
//
// 生产后果（2026-11-30 实测）：
//
//	SELECT attempt_count, COUNT(*) FROM request_logs
//	WHERE created_at >= NOW() - INTERVAL 7 DAY GROUP BY attempt_count;
//	→ attempt_count=0, n=2306   （100%）
//
// 于是「故障转移到底发生了多少次」这个问题在生产上无法回答，
// 也无法评估任何上下文/预算类缺陷的实际影响面。
//
// ## 方案
//
// 不修改 attempt() 的签名（它在 5 条调用链上，且内部还会递归调用自己
// 做 400 降级重试）。改为在 App 上挂一个**请求级**回调：
//
//	ctx 里放 attemptCounter（handler 创建，带 bag）
//	attempt() 真正发上游前调用 attemptCount(ctx)
//
// 用 context 而非 App 字段，是为了并发安全：App 是全局单例，
// 挂在它上面会让并发请求互相覆盖计数。
package app

import (
	"context"
	"sync/atomic"
)

// attemptCounterKey context 键（私有类型，避免与其他包的键冲突）
type attemptCounterKey struct{}

// AttemptCounter 一次请求内的上游尝试计数器
//
// 并发安全：同一次尝试可能被 400 降级重试在同一 goroutine 内累加，
// 用 atomic 保证即使将来有多 goroutine 重试也不会丢失计数。
type AttemptCounter struct {
	n      atomic.Int64
	onIncr func(total int)
}

// NewAttemptCounter 创建计数器；onIncr 可为 nil（只计数不回调）
func NewAttemptCounter(onIncr func(total int)) *AttemptCounter {
	return &AttemptCounter{onIncr: onIncr}
}

// Inc 尝试次数 +1，返回累加后的值
func (c *AttemptCounter) Inc() int {
	if c == nil {
		return 0
	}
	v := int(c.n.Add(1))
	if c.onIncr != nil {
		c.onIncr(v)
	}
	return v
}

// Total 当前累计次数
func (c *AttemptCounter) Total() int {
	if c == nil {
		return 0
	}
	return int(c.n.Load())
}

// WithAttemptCounter 把计数器放进 context
func WithAttemptCounter(ctx context.Context, c *AttemptCounter) context.Context {
	if ctx == nil || c == nil {
		return ctx
	}
	return context.WithValue(ctx, attemptCounterKey{}, c)
}

// attemptCount 从 context 取计数器并 +1
//
// attempt() 在真正调用 ForwardOnceCtx **之前**调用它，因此计数与
// 「实际发出的上游请求数」一一对应（含换密钥、换源、400 降级重试）。
func attemptCount(ctx context.Context) {
	if ctx == nil {
		return
	}
	if c, ok := ctx.Value(attemptCounterKey{}).(*AttemptCounter); ok && c != nil {
		c.Inc()
	}
}
