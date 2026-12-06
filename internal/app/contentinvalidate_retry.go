// 缓存失效失败的补偿重试（2026-12-06）。
//
// ## 为什么需要它
//
// 内容缓存不设过期时间，正确性完全押在「修改时那次 DEL 成功」上。
// Redis 短暂不可用（连接池耗尽、网络抖动、或连续失败 2 次触发 30 秒熔断）时，
// DEL 会失败——若不补偿，旧内容会被永久读下去，且没有任何自愈机会。
//
// 以前有 3600 秒过期兜底，最坏 1 小时后自动恢复；现在没有这个兜底了，
// 必须自己把「删失败」这件事记住并在 Redis 恢复后补上。
//
// ## 设计
//
//   - 待补偿的键放进程内存（不依赖 Redis，因为故障的正是 Redis）
//   - 同一键重复失败只记一次（用 map 去重）
//   - 由调度器每分钟尝试一次，成功后移除
//   - 超过 maxRetryAge 仍失败的键保留但降频告警，不无限刷日志
//
// ## 为什么不做持久化
//
// 待补偿表只活在进程内，进程重启就丢。这可以接受：
// 进程重启会重建 L1，且 Redis 若也重启过，实例指纹机制会整体作废缓存
// （见 contentblock_epoch.go），反而覆盖了这种场景。
// 为一张极低频、且大概率一分钟内就能补上的表引入磁盘持久化不值得。
package app

import (
	"log"
	"sync"
	"time"
)

// contentRetry 待补删的缓存键
var contentRetry struct {
	mu   sync.Mutex
	keys map[string]time.Time // cacheKey → 首次失败时间
}

// contentRetryMaxAge 超过这个时长仍未补删成功就告警
//
// 5 分钟：正常抖动（连接池耗尽、30 秒熔断）远小于这个值。
// 超过它说明 Redis 有持续性问题，需要人介入，不该继续静默。
const contentRetryMaxAge = 5 * time.Minute

// contentInvalidatePending 登记一个待补删的缓存键
func (a *App) contentInvalidatePending(cacheKey string) {
	if cacheKey == "" {
		return
	}
	contentRetry.mu.Lock()
	if contentRetry.keys == nil {
		contentRetry.keys = make(map[string]time.Time)
	}
	// 已登记的不覆盖首次失败时间：保留最早的那次，
	// 这样才能准确判断「这个键已经多久没删掉了」。
	if _, ok := contentRetry.keys[cacheKey]; !ok {
		contentRetry.keys[cacheKey] = time.Now()
	}
	contentRetry.mu.Unlock()
}

// ContentRetryInvalidations 补删所有待补偿的缓存键，返回成功补删的数量
//
// 由调度器每分钟调用一次（见 scheduler.go 的 tick）。
// 失败的不移除，留待下次；超过 contentRetryMaxAge 的额外告警一次。
func (a *App) ContentRetryInvalidations() int {
	if a.Redis == nil {
		return 0
	}
	contentRetry.mu.Lock()
	if len(contentRetry.keys) == 0 {
		contentRetry.mu.Unlock()
		return 0
	}
	// 拷贝一份再处理，避免持锁做网络 IO（DEL 可能阻塞到超时）
	pending := make(map[string]time.Time, len(contentRetry.keys))
	for k, v := range contentRetry.keys {
		pending[k] = v
	}
	contentRetry.mu.Unlock()

	done := 0
	for cacheKey, since := range pending {
		_, err := a.Redis.Del(cacheKey)
		if err == nil {
			contentRetry.mu.Lock()
			delete(contentRetry.keys, cacheKey)
			contentRetry.mu.Unlock()
			done++
			log.Printf("内容缓存补删成功 %s（延迟 %s）", cacheKey, time.Since(since).Round(time.Second))
			continue
		}
		if time.Since(since) > contentRetryMaxAge {
			log.Printf("警告：内容缓存失效持续失败 %s（已 %s）：%v —— 前台可能一直在显示旧内容",
				cacheKey, time.Since(since).Round(time.Minute), err)
		}
	}
	return done
}

// ContentInvalidatePendingCount 待补删数量（诊断用）
func (a *App) ContentInvalidatePendingCount() int {
	contentRetry.mu.Lock()
	defer contentRetry.mu.Unlock()
	return len(contentRetry.keys)
}
