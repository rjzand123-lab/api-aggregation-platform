// model_meta 缓存失效失败的补偿重试（2026-12-06）。
//
// ## 为什么需要它
//
// model_meta 的 Redis 缓存不设过期时间（见 modelmeta_cache.go），
// 正确性完全押在「修改时那次 DEL 成功」上。Redis 短暂不可用
// （连接池耗尽、网络抖动、或连续失败 2 次触发 30 秒熔断）时 DEL 会失败——
// 若不补偿，旧的模型能力 / 上下文长度 / 思考档位会被永久读下去，
// 且没有任何自愈机会，管理员只会看到「改了没反应」。
//
// ## 设计（与 contentinvalidate_retry.go 同构，但独立一张表）
//
//   - 待补偿的键放进程内存（不依赖 Redis，因为故障的正是 Redis）
//   - 同一键重复失败只记一次（用 map 去重，保留首次失败时间）
//   - 由调度器每分钟尝试一次，成功后移除
//   - 超过 maxAge 仍失败的键降频告警，不无限刷日志
//
// ## 为什么不复用 contentRetry 那张表
//
// 两张表的结构几乎一样，但**键空间与告警语义不同**：
// contentRetry 失败意味着「前台文案是旧的」，这里失败意味着
// 「模型能力判断是旧的」（会影响上下文裁剪与思考档位）。混在一张表里
// 会让「到底是哪类数据没失效」的排查变模糊——与 announcement_retry.go
// 拆表的理由相同。
package app

import (
	"log"
	"sync"
	"time"
)

// modelMetaRetryMaxAge 超过这个时长仍未补删成功就告警
//
// 5 分钟：正常抖动（连接池耗尽、30 秒熔断）远小于这个值。
// 超过它说明 Redis 有持续性问题，需要人介入。
const modelMetaRetryMaxAge = 5 * time.Minute

// modelMetaRetry 待补删的 model_meta 缓存键
var modelMetaRetry struct {
	mu   sync.Mutex
	keys map[string]time.Time // cacheKey → 首次失败时间
}

// modelMetaInvalidatePending 登记一个待补删的缓存键
func (a *App) modelMetaInvalidatePending(cacheKey string) {
	if cacheKey == "" {
		return
	}
	modelMetaRetry.mu.Lock()
	if modelMetaRetry.keys == nil {
		modelMetaRetry.keys = make(map[string]time.Time)
	}
	// 已登记的不覆盖首次失败时间：保留最早那次才能判断「多久没删掉」
	if _, ok := modelMetaRetry.keys[cacheKey]; !ok {
		modelMetaRetry.keys[cacheKey] = time.Now()
	}
	modelMetaRetry.mu.Unlock()
}

// ModelMetaRetryInvalidations 补删所有待补偿的键，返回成功补删的数量
//
// 由调度器每分钟调用一次（见 scheduler_content.go）。
// 失败的不移除，留待下次；超过 modelMetaRetryMaxAge 的额外告警一次。
func (a *App) ModelMetaRetryInvalidations() int {
	if a.Redis == nil {
		return 0
	}
	modelMetaRetry.mu.Lock()
	if len(modelMetaRetry.keys) == 0 {
		modelMetaRetry.mu.Unlock()
		return 0
	}
	// 拷贝一份再处理，避免持锁做网络 IO（DEL 可能阻塞到超时）
	pending := make(map[string]time.Time, len(modelMetaRetry.keys))
	for k, v := range modelMetaRetry.keys {
		pending[k] = v
	}
	modelMetaRetry.mu.Unlock()

	done := 0
	for cacheKey, since := range pending {
		if _, err := a.Redis.Del(cacheKey); err == nil {
			modelMetaRetry.mu.Lock()
			delete(modelMetaRetry.keys, cacheKey)
			modelMetaRetry.mu.Unlock()
			done++
			log.Printf("model_meta 缓存补删成功 %s（延迟 %s）",
				cacheKey, time.Since(since).Round(time.Second))
			continue
		}
		if time.Since(since) > modelMetaRetryMaxAge {
			log.Printf("警告：model_meta 缓存失效持续失败 %s（已 %s）—— 模型能力可能一直是旧值",
				cacheKey, time.Since(since).Round(time.Minute))
		}
	}
	return done
}

// ModelMetaInvalidatePendingCount 待补删数量（诊断用）
func (a *App) ModelMetaInvalidatePendingCount() int {
	modelMetaRetry.mu.Lock()
	defer modelMetaRetry.mu.Unlock()
	return len(modelMetaRetry.keys)
}
