// 公告缓存的时间边界计算（announcement_cache.go 按职责拆分）。
//
// ## 这个文件解决什么问题
//
// 公告的可见性会随时间变化：start_at 到点开始显示，end_at 到点停止显示。
// 若缓存永久有效，到点不会有任何写操作，公告就永远不会按预期出现/消失。
//
// 解法是算出「下一次可见性会变化的时刻」，把缓存 TTL 精确设到那里。
// 这样：
//   - 没有定时公告（绝大多数情况）→ 返回 0 → 缓存永久，零压力
//   - 有定时公告 → 返回精确时刻 → 到点自动回源，准确到秒
//
// ## 为什么查数据库而不是复用已缓存的结果
//
// 已缓存的结果是「当前生效」的子集，看不到「尚未生效」和「已过期」的公告，
// 而边界恰恰藏在这两类里（一条 12-10 生效的公告，现在根本不在结果里）。
// 所以必须单独查一次全表的窗口列。
//
// 这次查询只在**回源时**发生（缓存未命中/被删），不是每次读都查，
// 因此不违背「尽量减少压力」。
package app

import (
	"time"
)

// announceNextBoundary 下一次公告可见性变化的时刻（Unix 秒）；0 表示没有
//
// 只需看「最近的一个未来边界」，更远的边界会在那次回源后被重新计算。
func (a *App) announceNextBoundary() int64 {
	if a.DB == nil {
		return 0
	}
	// 只取未下架的：enabled=0 的公告永远不会显示，它的窗口无关紧要。
	// 这里刻意不把「时间过滤」写进 WHERE —— 要找的正是未来的 start_at
	// 和未来的 end_at，它们此刻都还不满足生效条件。
	rows, err := a.DB.Query(
		"SELECT start_at, end_at FROM announcements WHERE enabled = 1 " +
			"AND (start_at > NOW() OR end_at > NOW())")
	if err != nil {
		// 查不到边界时按 0 处理（永久缓存）。
		// 这是有意的降级方向：宁可让定时公告晚一点生效，
		// 也不要因为一次查询失败就把缓存设成很短、反复回源。
		return 0
	}
	now := a.Now().Unix()
	var next int64
	consider := func(v any) {
		s := ""
		if p, ok := v.([]byte); ok {
			s = string(p)
		} else if p, ok := v.(string); ok {
			s = p
		}
		if s == "" {
			return
		}
		t, err := time.ParseInLocation("2006-01-02 15:04:05", s, a.locOrLocal())
		if err != nil {
			return
		}
		u := t.Unix()
		if u <= now {
			return // 已过去，不是「未来边界」
		}
		if next == 0 || u < next {
			next = u
		}
	}
	for _, row := range rows {
		consider(row["start_at"])
		consider(row["end_at"])
	}
	return next
}

// locOrLocal 站内时区（拿不到就用本地时区）
//
// 与 announcement.go「时间比较交给 MySQL」的口径保持一致：
// 库里存的是站内时区的字面值，解析时也必须用同一个时区，
// 否则算出来的边界会差几个小时，公告提前或延后生效。
func (a *App) locOrLocal() *time.Location {
	if a.loc != nil {
		return a.loc
	}
	return time.Local
}
