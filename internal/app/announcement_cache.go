// 公告的缓存（2026-12-06）。
//
// ## 用户要求的口径
//
// 「直接持续缓存，直到下一次改完之后才立即删缓存获取最新的」——
// 与页面内容库同一套语义：**不设过期，改完立即失效**。
//
// ## 但公告比页面正文多一个维度：时间窗口
//
// 公告表有 start_at / end_at（见 migrate_announcement.go）：
//
//	start_at  NULL = 立即生效
//	end_at    NULL = 永久有效
//
// 生效判定在 SQL 里用 NOW() 做。于是「内容不变，但可见性会随时间变」：
// 管理员 12-08 排了一条 12-10 20:00 生效的公告，保存时它**不在结果集里**
// （start_at <= NOW() 不成立）。若此时写入永久缓存，到 12-10 20:00
// 不会有任何写操作发生 → 没人删缓存 → 这条公告永远不出现。
//
// ## 解法：缓存有效期 = 到下一条公告生效/过期的时间
//
// 不采用「固定 60 秒 TTL」——那是每 60 秒无条件回源一次，
// 明明没有时间边界也要白查库，与「尽量减少压力」的目标相反。
//
// 而是精确算出「下一次可见性会变化的时刻」：
//   - 没有任何定时公告 → 缓存**永久**（零压力，覆盖绝大多数场景）
//   - 有定时公告 → 缓存活到那个边界点，到点自动失效回源
//
// 这样既零轮询，又保证定时公告精确到秒生效。
//
// ## 缓存里存什么
//
// 存**已过滤好的结果**（当前生效的列表 / 历史列表），不存全表。
// 因为过滤依赖 NOW()，存全表再在 Go 里过滤就要自己处理时区，
// 与「时间比较放在 SQL 里」的既有决策冲突（见 announcement.go 的注释）。
package app

import (
	"encoding/json"
	"time"
)

// 公告缓存键
const (
	announceCacheActive  = "announce:active"
	announceCacheHistory = "announce:history"
)

// announceCacheL1TTL L1 缓存时长
//
// 与内容库一致取 5 秒：L1 无法被其它实例的写操作通知到，
// 只能靠自身过期收敛。真正省压力的是 Redis 那一层。
const announceCacheL1TTL = 5 * time.Second

// announceCache 公告缓存条目
//
// 除了数据本身，还记录「下次可见性可能变化的时刻」。
// 存进缓存而不是每次重算，是为了让「读到缓存」这条路径零额外开销。
type announceCache struct {
	Items []Announcement `json:"items"`
	// NextBoundary 下一次生效/过期的时刻（Unix 秒）；0 = 没有定时公告，永不需要回源
	NextBoundary int64 `json:"next_boundary"`
}

// AnnouncementsActiveCached 带缓存的「当前生效公告」
//
// 与 AnnouncementsActive 的区别只在「结果从哪来」，
// 返回内容与语义完全一致。
func (a *App) AnnouncementsActiveCached() ([]Announcement, error) {
	return a.announceCached(announceCacheActive, a.AnnouncementsActive)
}

// AnnouncementHistoryCached 带缓存的「历史公告」
//
// 历史列表**不过滤时间窗口**（见 AnnouncementHistory 注释），
// 因此它没有时间边界，缓存永久有效。
func (a *App) AnnouncementHistoryCached() ([]Announcement, error) {
	return a.announceCached(announceCacheHistory, a.AnnouncementHistory)
}

// announceCached 通用缓存读取
//
// 三态与内容库一致：命中返回、miss 回源并回填、出错回源（不写缓存）。
func (a *App) announceCached(cacheKey string, load func() ([]Announcement, error)) ([]Announcement, error) {
	// L1
	if a.l1 != nil {
		if v, ok := a.l1.get(cacheKey); ok {
			if c, ok := v.(*announceCache); ok && c != nil {
				return c.Items, nil
			}
		}
	}

	// Redis
	if a.Redis != nil && a.DB != nil {
		if raw, err := a.Redis.Get(cacheKey); err == nil && raw != "" {
			if c := announceDecode(raw); c != nil {
				a.announceCacheL1(cacheKey, c)
				return c.Items, nil
			}
		}
	}

	// 回源
	items, err := load()
	if err != nil {
		// 出错不写缓存：避免把一次抖动钉死
		return items, err
	}
	c := &announceCache{Items: items, NextBoundary: a.announceNextBoundary()}
	a.announceCacheStore(cacheKey, c)
	a.announceCacheL1(cacheKey, c)
	return items, nil
}

// announceCacheStore 写 Redis
//
// 关键：没有时间边界时**不设过期**（永久）；有边界时把 TTL 精确设到边界。
// 这是「既零压力又准确」的核心，不能用固定 TTL 代替。
func (a *App) announceCacheStore(cacheKey string, c *announceCache) {
	if a.Redis == nil {
		return
	}
	raw := announceEncode(c)
	if raw == "" {
		return
	}
	if c.NextBoundary <= 0 {
		_ = a.Redis.Set(cacheKey, raw)
		return
	}
	ttl := c.NextBoundary - time.Now().Unix()
	if ttl < 1 {
		// 边界已过（例如刚好在计算与写入之间跨过）：给个最小 1 秒，
		// 下次读就会回源。不写 0/负数——Redis 会当非法 TTL 报错。
		ttl = 1
	}
	_ = a.Redis.SetEX(cacheKey, int(ttl), raw)
}

// announceCacheL1 写进程内缓存
func (a *App) announceCacheL1(cacheKey string, c *announceCache) {
	if a.l1 == nil {
		return
	}
	a.l1.set(cacheKey, c, announceCacheL1TTL)
}

// AnnouncementInvalidate 失效公告缓存
//
// 后台增/改/删公告后必须调用，否则旧内容会一直显示。
// 两条键一起删：生效列表与历史列表都受写入影响。
func (a *App) AnnouncementInvalidate() {
	for _, k := range []string{announceCacheActive, announceCacheHistory} {
		if a.l1 != nil {
			a.l1.del(k)
		}
		if a.Redis != nil {
			if _, err := a.Redis.Del(k); err != nil {
				// 与内容库同样的理由：删失败必须留痕，否则旧公告永远不消失
				a.announceInvalidatePending(k)
			}
		}
	}
}

// announceDecode 解缓存；失败返回 nil（视为未命中，回源自愈）
func announceDecode(raw string) *announceCache {
	if raw == "" {
		return nil
	}
	var c announceCache
	if err := json.Unmarshal([]byte(raw), &c); err != nil {
		return nil
	}
	return &c
}

// announceEncode 序列化
func announceEncode(c *announceCache) string {
	if c == nil {
		return ""
	}
	b, err := json.Marshal(c)
	if err != nil {
		return ""
	}
	return string(b)
}
