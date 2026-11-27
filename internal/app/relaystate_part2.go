// 本文件由 relaystate.go 按职责拆分而来（原文件超 200 行硬上限）。
package app

import (
	"encoding/json"
)

// RelayStateSaveCredits 缓存积分结果（失败时只写错误，不覆盖上次成功值）
func (a *App) RelayStateSaveCredits(sourceID int, accountKey string, credits map[string]any, errMsg string) error {
	fields := map[string]any{
		"credits_at":    a.Now().Unix(),
		"credits_error": truncateString(errMsg, 255),
	}
	// 只有拿到真实数值才写：nil 不能进 SQL（会被拼成 '<nil>'，
	// MySQL 报 Incorrect decimal value 1366，整条积分更新因此失败）。
	// 指针类型（*float64）要先解引用，驱动不会自动处理。
	if errMsg == "" {
		if f, ok := toFloatPtr(credits["remain"]); ok {
			fields["credits_remain"] = f
		}
		if f, ok := toFloatPtr(credits["total"]); ok {
			fields["credits_total"] = f
		}
		if f, ok := toFloatPtr(credits["consumed"]); ok {
			fields["credits_consumed"] = f
		}
		if f, ok := toFloatPtr(credits["ratio"]); ok {
			fields["credits_ratio"] = f
		}
		// 套餐明细：有就存 JSON，没有则不动旧值（换协议/上游临时不返回明细时，
		// 不该把上次查到的套餐清空——那会让界面突然「查不到套餐」）
		if pkgs, ok := credits["packages"]; ok && pkgs != nil {
			if b, err := json.Marshal(pkgs); err == nil {
				fields["credits_packages"] = truncateString(string(b), 8000)
			}
		}
	}
	return a.RelayStateUpsert(sourceID, accountKey, fields)
}

// RelayCheckinSettled 该状态是否「已了结」（今天不必再签）
//
// claimed/already/unsupported/disabled 都算已了结：成功、今天已签、
// 上游没有该活动、活动已关闭，重试都不会有不同的结果。
// failed 不算：它是网络抖动/凭据过期这类可能自愈的失败，必须允许当天重试。
func RelayCheckinSettled(state string) bool {
	switch state {
	case "claimed", "already", "unsupported", "disabled":
		return true
	}
	return false
}

// RelayCheckinSucceeded 该状态是否代表「签到动作真的成功了」
//
// 与 RelayCheckinSettled 是**两个不同的语义**，不能混用（2026-11-25 修复）：
//
//	settled   = 今天不必再签（含「上游根本没有签到活动」）
//	succeeded = 确实签到成功，可以显示「最近签到时间」
//
// 混用的后果（线上现象）：Trae 账号返回 disabled→unsupported（该账号无签到
// 活动），settled 为真 → 前端写入 last_at → 账号旁边显示「今天 HH:MM」的
// 绿点，看起来像签到成功了，实际一次都没签。用户据此以为额度已领，等到
// 发现没有时已过了一天。
//
// 所以只有 claimed / already 才回写签到时间：
//   - claimed  本次签到成功
//   - already  上游说今天已经签过（时刻是真实的，只是不是这一刻）
//
// unsupported / disabled 只标记「已了结」，不写时间。
func RelayCheckinSucceeded(state string) bool {
	switch state {
	case "claimed", "already":
		return true
	}
	return false
}

// RelayCheckinClaim 尝试「抢占」某账号今天的签到权（跨进程互斥，返回是否抢到）
//
// 为什么需要它（备用站共库事故）：
//
//	本服务的签到调度靠 runtime/relay-cron.lock 防重入，但**那个锁只在单站点内有效**。
//	线上存在第二个站点（api.yiqion.top）连着同一个数据库、跑着同一套调度，
//	两边的锁文件与 Redis 前缀都不同（aiapi: / beigo:），彼此完全看不见。
//	结果同一账号同一分钟被两个进程各签一次：既重复打上游（易触发风控），
//	又互相覆盖 next_checkin_at（一边刚排好明天，另一边又按旧值重排）。
//
// 解法：把「今天这个账号已经被谁领走」写进数据库行本身，用一条原子 UPDATE 抢占。
// 判据与 cron 的入队条件一致（enabled + 到期 + 今天还没了结），但**在 SQL 里
// 一次性完成判断与写入**——MySQL 的行锁保证只有一个进程能拿到 affected=1，
// 另一个拿到 0 直接跳过。这样无需分布式锁，也不依赖 Redis 前缀一致。
//
// 抢到后立即把 last_checkin_date 占成今天（state 记为 failed 的占位语义由调用方
// 随后覆盖）：即使进程在签到途中崩溃，今天也不会被另一个进程重复签。
// 若签到失败，RelayStateSaveCheckin 会把 last_checkin_date 写回 NULL 放行重试。
func (a *App) RelayCheckinClaim(sourceID int, accountKey string, now int64) bool {
	if sourceID <= 0 || accountKey == "" {
		return false
	}
	today := a.Now().Format("2006-01-02")
	// 一条语句完成「条件判断 + 占用」：
	//   - checkin_enabled = 1            该账号开着自动签到
	//   - next_checkin_at <= now          已到点
	//   - last_checkin_date <> today      今天还没了结（NULL 也满足）
	// affected rows 用 clientFoundRows 语义 = matched，因此 1 表示抢到、0 表示别人抢先。
	affected, _, err := a.DB.Exec(
		"UPDATE relay_account_state SET last_checkin_date = ? "+
			"WHERE source_id = ? AND account_key = ? AND checkin_enabled = 1 "+
			"AND next_checkin_at IS NOT NULL AND next_checkin_at <= ? "+
			"AND (last_checkin_date IS NULL OR last_checkin_date <> ?)",
		today, sourceID, accountKey, now, today)
	if err != nil {
		// 抢锁失败按「没抢到」处理：宁可这轮跳过，也不冒重复签到的风险
		return false
	}
	return affected > 0
}

// RelayStateSaveCheckin 记录一次签到结果，并写入下一次时间
//
// last_checkin_date 的写法是**签到能否重试的开关**（对齐 PHP relay_state_save_checkin
// 的 `$terminal ? today : null`）：
//   - 已了结（settled）→ 写今天，cron 的 `LastCheckinDate != today` 会挡住当天再签；
//   - 失败 → 写 NULL，当天仍可被重试逻辑接住。
//
// 早期这里无条件写今天，导致**失败后当天永不重试**：cron 排出的
// 「30 分钟后重试」时间写进 next_checkin_at，却因为日期已是今天而被入队条件
// 直接拦掉，只能等第二天——表现为「昨天有账号没签到」。
//
// last_checkin_at 与 last_checkin_date **不是一回事**（2026-11-25 修复）：
//
//	date 回答「今天还要不要签」（settled 即写今天）
//	at   回答「最近一次真正签成功是什么时候」（只有 succeeded 才写）
//
// 之前 at 也是无条件写，于是「该账号没有签到活动」（unsupported/disabled）
// 和「签到失败」都会留下一个时间戳，前端拿它渲染成「今天 HH:MM」的绿点，
// 把「根本没签」显示成「已签到」。现在失败/无活动时写 NULL，前端保留
// 上一次真实签到时间（applyCheckin 对空值不覆盖）。
func (a *App) RelayStateSaveCheckin(sourceID int, accountKey string, state, msg string, next *int64) error {
	var lastDate any // nil → 写 NULL（失败时允许当天重试）
	if RelayCheckinSettled(state) {
		lastDate = a.Now().Format("2006-01-02")
	}
	// 只有真的签成功才留时刻；失败与「无签到活动」写 NULL
	var lastAt any
	if RelayCheckinSucceeded(state) {
		lastAt = a.Now().Unix()
	}
	fields := map[string]any{
		"last_checkin_state": truncateString(state, 16),
		"last_checkin_msg":   truncateString(msg, 255),
		"last_checkin_at":    lastAt,
		"last_checkin_date":  lastDate,
	}
	// 连续失败计数（2026-11-27）：决定下一次的退避步长。
	//
	// 成功或「今天已签」都算本轮结束，计数清零；失败才 +1。
	if RelayCheckinSettled(state) {
		fields["checkin_failures"] = 0
	} else {
		fields["checkin_failures"] = a.relayCheckinFailures(sourceID, accountKey) + 1
	}
	// next 是 *int64：必须解引用后传值，直接塞指针会被 driver 拼成 '<nil>'，
	// MySQL 报 Data truncated 1265，整条签到结果写不进去。
	if next != nil {
		fields["next_checkin_at"] = *next
	} else {
		fields["next_checkin_at"] = nil
	}
	return a.RelayStateUpsert(sourceID, accountKey, fields)
}

func truncateString(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n])
}

// relayCheckinFailures 该账号当前的签到连续失败次数
//
// 读不到（新账号/查询失败）一律按 0 处理：退避从 30 秒起，
// 这是最积极的一档，宁可多试一次也不要把新账号晾半小时。
func (a *App) relayCheckinFailures(sourceID int, accountKey string) int {
	row, err := a.DB.QueryRow(
		"SELECT checkin_failures FROM relay_account_state WHERE source_id = ? AND account_key = ?",
		sourceID, accountKey)
	if err != nil || row == nil {
		return 0
	}
	return intOf(row, "checkin_failures")
}

// sourceProtocol 按源 id 取协议名（用于补齐 relay_account_state.protocol 必填列）
func (a *App) sourceProtocol(sourceID int) (string, error) {
	row, err := a.DB.QueryRow("SELECT protocol FROM api_sources WHERE id = ?", sourceID)
	if err != nil || row == nil {
		return "", err
	}
	return strOf(row, "protocol"), nil
}

// toFloatPtr 把 any 解成 float64；指针/ nil 都能正确处理
//
// 存在的意义：积分结果里 remain 是 float64，total/consumed/ratio 是 *float64，
// 混在 map 里直接写库会让 NULL 变成 '<nil>' 字符串导致 SQL 报错。
func toFloatPtr(v any) (float64, bool) {
	switch x := v.(type) {
	case nil:
		return 0, false
	case float64:
		return x, true
	case *float64:
		if x == nil {
			return 0, false
		}
		return *x, true
	}
	return 0, false
}
