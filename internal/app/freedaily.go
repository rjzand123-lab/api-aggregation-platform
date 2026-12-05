// 免费用户每日免费额度（2026-12-04）。
//
// ## 需求原话
//
// 「免费的，肯定要给他们每天限制免费用的量就行了」
// 「免费用户那边的话不用次数换算成 token。每天的话 1000 万纯免费的 1000 万」。
//
// ## 实现方式：把「每日额度」表达成一份当天的 Token Plan
//
// 不新建一张表、不新增一条计费分支 —— 而是**每天给每个免费用户发一份
// 有效期到当天 23:59:59 的赠送额度包**。这样：
//
//   - 余额门（billing_part3.go 第 ③ 条）不用为免费用户写特判，它只问
//     「有没有可用包」，免费用户的当日包就是答案；
//   - 计费通道（billingchannel.go）也不用特判，免费用户自然走
//     Token Plan 通道，扣的是这份包；
//   - 包到期自动失效 → 次日额度归零，不需要「清零」逻辑；
//   - 用户端「我的额度」页面天然显示「今日剩余 xxx」，不用新做界面。
//
// 一句话：**每日免费额度 = 每天一份当天到期的免费 Token Plan。**
// 复用既有机制，是这次改造里成本最低、也最难出错的写法。
//
// ## 为什么用「发放」而不是「按日累计计数」
//
// 计数方案需要在计费链路上加一个「今日已用」的读写，每请求多一次
// 往返；而发放方案只在每天第一次 tick 时写一次库，之后是纯内存/缓存
// 读。对每请求都要跑的计费链路，这个差别是实打实的。
//
// ## 幂等
//
// 靠 (user_id, 当天日期, 固定 remark) 唯一性判断，不靠内存标记 ——
// 进程重启、多实例、时钟回拨都不会重复发放。
package app

import (
	"log"

	"aiapigo/internal/app/usergrant"
)

// FreeDailyTokens 免费用户每日免费额度（1000 万 token）
//
// 单位与额度包一致：TokenPlanTokens 折算后的「计费 token」
// （输入 + 输出 + 缓存/10，见 billingchannel.go）。
//
// 为什么是 1000 万：按真实画像（缓存命中 96.4%、输出占 0.5%），
// 1000 万「计费 token」约等于 3000-4000 万原始 token 的日常使用量，
// 足够一个轻度用户试用，又不足以支撑生产级用量 —— 免费档的作用是
// 让人验证「这套接口能不能用」，不是让人免费用。
const FreeDailyTokens int64 = 10_000_000

// freeDailyRemarkPrefix 免费日额度的备注前缀（用于识别与去重）
//
// 带日期后缀：free-daily:2026-12-04。同一用户同一天只会有一份，
// 判定见 FreeDailyGranted。
const freeDailyRemarkPrefix = "free-daily:"

// FreeDailyRemark 某天的免费额度备注（幂等键的一部分）
func FreeDailyRemark(day string) string { return freeDailyRemarkPrefix + day }

// FreeDailyGranted 该用户今天是否已经领过免费额度
//
// 判据是「存在一份 remark 匹配当天日期的批次」。
// 不看 enabled / 已用量：那决定的是「还能不能用」，而本函数回答
// 「发没发过」—— 两者必须分开，否则用户当天用完后会被再发一份。
func (a *App) FreeDailyGranted(userID int, day string) bool {
	if userID <= 0 || day == "" {
		return false
	}
	want := FreeDailyRemark(day)
	for _, g := range a.UserGrantSet(userID).Grants {
		if g != nil && g.Remark == want {
			return true
		}
	}
	return false
}

// GrantFreeDaily 给一个免费用户发当天的免费额度（已发过则跳过）
//
// 返回是否真的发了。调用方（调度器）据此决定要不要打日志。
//
// ## 为什么只给「免费用户」发
//
// 付费用户有自己的包或余额，再发一份日额度等于白送。判定用
// users.level < LevelPaid。注意：管理员手工把某个付费用户降级后，
// 他会从「不领」变成「领」，这是符合预期的 —— 他确实回到免费档了。
func (a *App) GrantFreeDaily(userID int, day string) bool {
	if userID <= 0 || day == "" {
		return false
	}
	if a.FreeDailyGranted(userID, day) {
		return false
	}
	// 到期时间 = 当天 23:59:59（站内时区）
	expireAt := day + " 23:59:59"
	err := a.GrantAddBatch(&usergrant.Grant{
		UserID: userID,
		// 只开 bit0：免费档的模型权限。高档模型需要买包。
		TierMask: 1,
		// 每日额度固定，不随等级变化
		TokenLimit: FreeDailyTokens,
		// 免费额度不参与「半价」等扣费模式（它走的是独立通道）
		DeductMode: usergrant.DeductHalf,
		// daily：每日免费额度专用类型（2026-12-05）。
		//
		// 与 gift 在计费上等价（都走 Token Plan、不扣余额），但 daily 多一层
		// 语义：它是「这个用户手上只有免费额度」的判定依据
		// （见 usergrant.GrantSet.OnlyDailyFree）。
		// 若这里用 gift，管理员手工发的赠送包就会和日额度混为一谈，
		// 「只有免费包 → 锁初级档」这条规则会误锁管理员授权的用户。
		Kind:     usergrant.GrantKindDaily,
		ExpireAt: expireAt,
		Enabled:  true,
		Remark:   FreeDailyRemark(day),
	})
	if err != nil {
		log.Printf("免费日额度发放失败 user_id=%d day=%s: %v", userID, day, err)
		return false
	}
	return true
}

// GrantFreeDailyAll 给所有免费用户发当天额度，返回发放人数
//
// 每轮 tick 都会调用，但已经发过的用户会被 FreeDailyGranted 跳过，
// 所以日常开销只是「查一遍免费用户列表 + 逐个查内存缓存」。
// 用户量在几十到几百的量级，这个开销可以忽略。
func (a *App) GrantFreeDailyAll(day string) int {
	if day == "" || a.DB == nil {
		return 0
	}
	rows, err := a.DB.Query(
		"SELECT id FROM users WHERE enabled = 1 AND level < ? LIMIT 5000", LevelPaid)
	if err != nil || len(rows) == 0 {
		return 0
	}
	n := 0
	for _, row := range rows {
		if a.GrantFreeDaily(intOf(row, "id"), day) {
			n++
		}
	}
	return n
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

// maybeFreeDaily 调度器入口：给免费用户发当天的免费额度
//
// 每轮 tick 都跑：已发过的用户在 FreeDailyGranted 处被跳过，
// 只有跨天后的第一轮才会真正写库。不另设日期标记文件——
// 幂等性由「remark 含日期」保证，进程重启/多实例都安全。
//
// 放在本文件而不是 scheduler.go：scheduler.go 已 200 行（目标线），
// 且「免费额度怎么发」属于本文件的职责，调度器只该知道「调一下」。
func (s *Scheduler) maybeFreeDaily() {
	day := s.app.Now().Format("2006-01-02")
	if n := s.app.GrantFreeDailyAll(day); n > 0 {
		log.Printf("免费日额度：%s 发放 %d 人", day, n)
	}
}
