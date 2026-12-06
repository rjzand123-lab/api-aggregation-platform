// 公告缓存失效失败的补偿（2026-12-06）。
//
// 与内容库同因：公告缓存不设过期（无定时公告时），
// 删失败就会让旧公告永远不消失。因此同样需要留痕 + 重试。
//
// 不复用 contentRetry 那张表：两者的键空间和告警语义不同，
// 混在一起会让「哪条内容没删掉」的排查变模糊。
package app

import (
	"log"
	"sync"
	"time"
)

var announceRetry struct {
	mu   sync.Mutex
	keys map[string]time.Time
}

// announceInvalidatePending 登记待补删的公告缓存键
func (a *App) announceInvalidatePending(cacheKey string) {
	if cacheKey == "" {
		return
	}
	announceRetry.mu.Lock()
	if announceRetry.keys == nil {
		announceRetry.keys = make(map[string]time.Time)
	}
	if _, ok := announceRetry.keys[cacheKey]; !ok {
		announceRetry.keys[cacheKey] = time.Now()
	}
	announceRetry.mu.Unlock()
	log.Printf("公告缓存失效失败（已登记重试）%s", cacheKey)
}

// AnnouncementRetryInvalidations 补删公告缓存，返回成功数
func (a *App) AnnouncementRetryInvalidations() int {
	if a.Redis == nil {
		return 0
	}
	announceRetry.mu.Lock()
	if len(announceRetry.keys) == 0 {
		announceRetry.mu.Unlock()
		return 0
	}
	pending := make(map[string]time.Time, len(announceRetry.keys))
	for k, v := range announceRetry.keys {
		pending[k] = v
	}
	announceRetry.mu.Unlock()

	done := 0
	for k, since := range pending {
		if _, err := a.Redis.Del(k); err == nil {
			announceRetry.mu.Lock()
			delete(announceRetry.keys, k)
			announceRetry.mu.Unlock()
			done++
			continue
		}
		if time.Since(since) > 5*time.Minute {
			log.Printf("警告：公告缓存失效持续失败 %s（已 %s）—— 前台可能一直显示旧公告",
				k, time.Since(since).Round(time.Minute))
		}
	}
	return done
}

// AnnouncementInvalidatePendingCount 待补删数量（诊断用）
func (a *App) AnnouncementInvalidatePendingCount() int {
	announceRetry.mu.Lock()
	defer announceRetry.mu.Unlock()
	return len(announceRetry.keys)
}
