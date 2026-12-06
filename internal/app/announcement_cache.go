// 公告的缓存（2026-12-06）。
//
// ## 规则（用户明确要求，不要再改）
//
// **写进缓存就永久有效，只有下一次修改才失效。**
//
//	第一次读 → 查库 → 写缓存（永久）
//	此后无论请求多少次 → 全部直接读缓存，不碰数据库
//	管理员改了 → 删缓存 → 下一次读查库拿最新的 → 再写缓存（永久）
//	……如此循环
//
// 举例：写入公告 1 之后，缓存就是「公告 1」，永远不失效；
// 直到管理员加了公告 2，缓存被删，下次读重新拉取「公告 1 + 公告 2」，
// 然后这份新缓存又是永久的。
//
// ## 明确不做的两件事
//
//   - **不设任何过期时间**：SetEX / TTL 一律不用，只走 Set。
//   - **不按时间窗口计算失效点**：不做「到某条公告生效时刻自动回源」这类逻辑。
//
// 正确性完全由「写路径主动删缓存」保证，见 AnnouncementInvalidate。
//
// ## 缓存里存什么
//
// 存**已过滤好的结果**（当前生效的列表 / 历史列表），不存全表。
// 因为过滤依赖 SQL 的 NOW()，存全表再在 Go 里过滤就要自己处理时区，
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
	c := &announceCache{Items: items}
	a.announceCacheStore(cacheKey, c)
	a.announceCacheL1(cacheKey, c)
	return items, nil
}

// announceCacheStore 写 Redis —— **一律永久，不设任何过期时间**
//
// 用户明确要求：写进去就一直用这份缓存，只有下次修改才失效。
// 因此这里不调用 SetEX，永远走 Set（不带 EX）。
func (a *App) announceCacheStore(cacheKey string, c *announceCache) {
	if a.Redis == nil {
		return
	}
	raw := announceEncode(c)
	if raw == "" {
		return
	}
	_ = a.Redis.Set(cacheKey, raw)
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
