// 免费日额度的发放闸门与批量发放（2026-12-07 从 freedaily.go 拆出）。
//
// 拆分依据是职责：freedaily.go 回答「一份免费额度是什么形状、怎么发给一个人」，
// 本文件回答「怎么保证一天只发一次」「怎么给所有人发」以及「发完之后给前端看
// 什么」。前者是业务口径，后者是并发、调度与展示，混在同一个文件里最容易出的
// 错就是「拿缓存当唯一键」（正是审查 #6）。
package app

import (
	"log"
)

// claimFreeDaily 抢占「某用户某天的免费额度发放权」
//
// 返回 true = 本次由我发放；false = 今天已经发过（或别的实例正在发）。
//
// 判据是 free_daily_claims 的 (user_id, day) 主键：INSERT 成功即抢到，
// 1062 重复键即已发。这是**数据库级**的唯一性，进程重启、多实例、时钟
// 回拨都不会重复发放；内存与 Redis 都不参与判定。
//
// day 传的是站内时区的 YYYY-MM-DD（调用方取 a.Now()），跨时区部署时
// 与调度器的日期口径一致。
func (a *App) claimFreeDaily(userID int, day string) (bool, error) {
	if a.DB == nil || userID <= 0 || day == "" {
		return false, nil
	}
	_, _, err := a.DB.Exec("INSERT INTO free_daily_claims (user_id, day) VALUES (?, ?)", userID, day)
	if err == nil {
		return true, nil
	}
	if isDuplicateRowErr(err) {
		return false, nil // 1062：今天已经发过了
	}
	return false, err
}

// releaseFreeDailyClaim 发放失败时释放占位，让下一轮 tick 能重试
//
// 为什么必须回滚：占位是「今天这份归我发」的承诺，而实际发放在下一行才写库。
// 若发放失败却不释放，这个用户当天就再也拿不到免费额度（幂等保护反过来变成
// 「永久不发」）。删的只是刚插的那一行（主键 (user_id, day)），不会误放别人。
func (a *App) releaseFreeDailyClaim(userID int, day string) {
	if a.DB == nil || userID <= 0 || day == "" {
		return
	}
	a.DB.Exec("DELETE FROM free_daily_claims WHERE user_id = ? AND day = ?", userID, day)
}

// maybeFreeDaily 调度器入口：给免费用户发当天的免费额度
//
// 每轮 tick 都跑：已发过的用户在 FreeDailyGranted 处被跳过，
// 只有跨天后的第一轮才会真正写库。不另设日期标记文件——
// 幂等性由「remark 含日期」保证，进程重启/多实例都安全。
//
// 放在本文件而不是 scheduler.go：scheduler.go 已 200 行（目标线），
// 且「免费额度怎么发」属于本文件的职责，调度器只该知道「调一下」。
func (s *workerTasks) maybeFreeDaily() {
	day := s.app.Now().Format("2006-01-02")
	if n := s.app.GrantFreeDailyAll(day); n > 0 {
		log.Printf("免费日额度：%s 发放 %d 人", day, n)
	}
}

// FreeDailySummary 免费额度的展示信息（用户端「我的额度」用）
//
// 返回形如 {limit, used, remaining, expire_at}，调用方直接序列化。
// 没有当天批次时返回 limit=0 —— 前端据此显示「今日额度已用完/未发放」。
func (a *App) FreeDailySummary(userID int) map[string]any {
	out := map[string]any{
		"limit":     0,
		"used":      0,
		"remaining": 0,
		"expire_at": "",
		"daily":     FreeDailyTokens,
	}
	if userID <= 0 {
		return out
	}
	day := a.Now().Format("2006-01-02")
	want := FreeDailyRemark(day)
	for _, g := range a.UserGrantSet(userID).Grants {
		if g == nil || g.Remark != want {
			continue
		}
		rem := g.RemainingTokens()
		if rem < 0 {
			rem = 0 // 日额度恒为有限量，-1（不限）不该出现在这里
		}
		out["limit"] = g.TokenLimit
		out["used"] = g.TokenUsed
		out["remaining"] = rem
		out["expire_at"] = g.ExpireAt
		return out
	}
	return out
}
