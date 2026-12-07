// 扣费与请求日志的有界异步队列（2026-12-07 审查 #1）。
//
// ## 为什么必须是队列而不是裸 goroutine
//
// 早期每次成功请求都 go func(){LogRequest; BillingCharge}()：无队列、无背压、
// 无等待。并发突发时 goroutine 数量无上限，全在 mydb 连接池上排队；池满
// （PoolSize=24）等 15s 后 INSERT/UPDATE 全部落空 → 这次调用的钱没收、
// 日志也没有，且无重试无告警。进程退出时主流程直接关库，在途扣费同样丢。
//
// ## 现在的保证
//
//   - 固定 4 个 worker 串行消费，goroutine 数有界；
//   - 队列（容量 4096）满时 Submit **阻塞回压**，绝不丢弃——宁可慢一点；
//   - Close 关闭队列并等待在途任务全部落库（main 退出前先调，再关库）。
//
// ## 为什么同一任务里 LogRequest 与 BillingCharge 必须串行
//
// BillingCharge 要用 LogRequest 返回的 request_logs.id 回写 cost；两者若并发，
// UPDATE 可能跑在 INSERT 之前 → 影响 0 行 → cost 静默丢失。任务整体交给
// 同一个 worker，天然串行。
package app

import "sync"

const (
	// billingQueueSize 队列容量：峰值下可吸收的待处理任务数。
	billingQueueSize = 4096
	// billingWorkers 固定并发：与扣费/日志这种短事务匹配，不抢满 DB 连接池。
	billingWorkers = 4
)

type billingQueue struct {
	mu     sync.RWMutex
	ch     chan func()
	wg     sync.WaitGroup
	closed bool
	once   sync.Once
}

func newBillingQueue() *billingQueue {
	q := &billingQueue{ch: make(chan func(), billingQueueSize)}
	for i := 0; i < billingWorkers; i++ {
		q.wg.Add(1)
		go q.worker()
	}
	return q
}

func (q *billingQueue) worker() {
	defer q.wg.Done()
	for fn := range q.ch {
		fn()
	}
}

// Submit 提交任务。队列满时阻塞（回压），绝不丢弃。
// 队列已关闭（退出流程）时直接在当前 goroutine 执行，保证在途扣费不丢。
// nil 队列（单测里最小构造的 App）退化为同步执行。
func (q *billingQueue) Submit(fn func()) {
	if fn == nil {
		return
	}
	if q == nil {
		fn()
		return
	}
	// 读锁下发送：允许并发提交；Close 持写锁会等所有在途发送完成后再 close，
	// 因此不会出现「向已关闭 channel 发送」的 panic。
	q.mu.RLock()
	if q.closed {
		q.mu.RUnlock()
		fn()
		return
	}
	q.ch <- fn
	q.mu.RUnlock()
}

// Close 关闭队列并等待在途任务落库。可重复调用。
func (q *billingQueue) Close() {
	if q == nil {
		return
	}
	q.once.Do(func() {
		q.mu.Lock()
		q.closed = true
		close(q.ch)
		q.mu.Unlock()
		q.wg.Wait()
	})
}

// EnqueueBilling 提交一次「日志 + 扣费」任务到有界队列。
func (a *App) EnqueueBilling(fn func()) {
	if a == nil {
		if fn != nil {
			fn()
		}
		return
	}
	a.billq.Submit(fn)
}

// CloseBillingQueue 停止接收新任务并等待在途任务全部落库（进程退出前调用）。
func (a *App) CloseBillingQueue() {
	if a == nil {
		return
	}
	a.billq.Close()
}
