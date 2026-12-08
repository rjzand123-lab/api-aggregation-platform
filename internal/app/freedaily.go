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
// ## 幂等（2026-12-07 重写，审查 #6）
//
// 旧注释声称「靠 (user_id, 当天日期, 固定 remark) 唯一性判断」，而表上根本
// 没有这个唯一键——真正的判据是额度集合的**缓存快照**：两个实例各跑一次
// 调度、或缓存刚失效的窗口里，同一用户同一天会拿到两份日额度（直接资损）。
//
// 现在判据落到数据库：free_daily_claims (user_id, day) 主键，INSERT 成功
// 即「今天这份归我发」，1062 即「今天已发」。为什么不用
// UNIQUE(user_id, remark) 见 migrate_moneyfix.go 的表注释（空 remark 会撞）。
//
// FreeDailyGranted（缓存判定）保留下来只当**快路径**：省掉一次 INSERT，
// 不再承担幂等责任。
package app

import (
	"log"

	"aiapigo/internal/app/usergrant"
)

// FreeDailyTokens 免费用户每日免费额度（1000 万 token）
//
// 单位与额度包一致，且**就是原始 token**：缓存命中 + 未命中 + 输出
// 一视同仁累加，不打折（见 billing_tokens.go 的 tokenPlanCacheDivisor）。
// 所以「1000 万」就是用户当天能消耗的 1000 万个 token，不多不少。
//
// 为什么是 1000 万：免费档的作用是让人验证「这套接口能不能用」，
// 不是让人免费用。早期这个数按「计费 token」解释时，1000 万实际
// 能跑 6135 万原始 token，看板上出现「额度 1000 万、用量 2700 万」
// 的假象；改成原始 token 计数后两者同单位，不会再被读错。
const FreeDailyTokens int64 = 10_000_000

// freeDailyRemarkPrefix 免费日额度的备注前缀（用于识别与去重）
//
// 带日期后缀：free-daily:2026-12-04。同一用户同一天只会有一份，
// 判定见 FreeDailyGranted。
const freeDailyRemarkPrefix = "free-daily:"

// FreeDailyRemark 某天的免费额度备注（幂等键的一部分）
func FreeDailyRemark(day string) string { return freeDailyRemarkPrefix + day }

// FreeDailyGranted 该用户今天是否已经领过免费额度（**快路径判定**）
//
// 判据是「缓存里的额度集合中存在一份 remark 匹配当天日期的批次」。
// 不看 enabled / 已用量：那决定的是「还能不能用」，而本函数回答
// 「发没发过」—— 两者必须分开，否则用户当天用完后会被再发一份。
//
// 2026-12-07（审查 #6）：本函数**不再是**幂等依据。缓存可能过期、也可能
// 在两个实例里各自为空，真正的闸门是 free_daily_claims 的主键（见
// GrantFreeDaily）。这里返回 true 只是省掉一次 INSERT。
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
// ## 2026-12-07（审查 #6）：幂等由数据库主键保证，缓存只当快路径
//
// 「先查缓存，没有就发」在单进程里够用，多实例（或缓存刚失效）就会重复发放。
// 现在多一道 free_daily_claims 的占位：INSERT 成功才发，1062 直接当「今日已发」。
// 发放失败时**回滚占位**，让下一轮 tick 还能重试——否则一次偶发写库失败会让
// 这个用户当天彻底拿不到免费额度。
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
	// 数据库唯一键才是幂等闸：多个实例同时进来只有一个能拿到占位
	claimed, cerr := a.claimFreeDaily(userID, day)
	if cerr != nil {
		log.Printf("免费日额度占位失败 user_id=%d day=%s: %v", userID, day, cerr)
		return false
	}
	if !claimed {
		return false // 1062：今天已经被（自己或别的实例）发过了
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
		// 占位先回滚：否则这个用户当天再也发不出去（见 releaseFreeDailyClaim）
		a.releaseFreeDailyClaim(userID, day)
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
	// ## 2026-12-08：发给**所有人**，不再按等级筛选
	//
	// 需求方原话：「可以。发给所有人」。
	//
	// 背景：用户等级已恒定为 1（见 levels.go 的 2026-12-08 说明），
	// 而本查询原本是 `level < LevelPaid`（只发免费用户）。等级恒定后
	// 这个条件恒为假——**没有任何人会拿到日额度**，新注册用户进来
	// 什么都试不了。所以必须去掉等级条件。
	//
	// 成本方向：每个账号每天 1000 万 token，上游是免费号池，实际增量成本
	// 接近 0。若将来接官方价源，这个数字要重算（1000 万 × 账号数 × 成本单价）。
	rows, err := a.DB.Query(
		"SELECT id FROM users WHERE enabled = 1 LIMIT 5000")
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
