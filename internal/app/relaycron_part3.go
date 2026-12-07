// 本文件由 relaycron.go 按职责拆分而来（原文件超 200 行硬上限）。
package app

import (
	"log"
)

// relayCronSourceSQL cron 的选源 SQL
//
// 抽成函数只为一个目的：让「不得按 status 过滤」这条约束可被单测断言。
// 它曾经是 `status = 1`，导致停用源连签到一起停（详见 RelayCronRun 注释）。
//
// 条件只剩两条：
//   - user_id IS NULL  站内源，用户自建渠道不该由定时任务代签
//   - protocol IN (...) 协议白名单
func relayCronSourceSQL() string {
	return `SELECT id, protocol, status FROM api_sources
		 WHERE user_id IS NULL AND protocol IN (` + relayAccountProtocolSQL + `)
		 ORDER BY id ASC`
}

// relayCronSource 一个待调度的源（cron 选源的中间结构）
//
// 原来用匿名 struct 就地声明，抽成具名类型才能跨函数传递而不重复声明。
type relayCronSource struct {
	ID       int
	Protocol string
	Status   int
}

// relayCronLoadSources 查源并构造列表
//
// 错误原样上抛：调用方必须**立刻**返回空 summary，
// 不能继续往下走（下面还有贡献权益扫描等副作用，选源失败时不该执行）。
func (a *App) relayCronLoadSources() ([]relayCronSource, error) {
	rows, err := a.DB.Query(relayCronSourceSQL())
	if err != nil {
		return nil, err
	}
	var sources []relayCronSource
	for _, r := range rows {
		sources = append(sources, relayCronSource{
			ID: intOf(r, "id"), Protocol: strOf(r, "protocol"), Status: intOf(r, "status"),
		})
	}
	return sources, nil
}

// RelayCronRun 执行一次反代账号调度（对齐 PHP relay_cron_run）
//
// **源 status 不参与筛选**（2026-11-27 修正）。
//
// 原来的条件是 `status = 1`，于是「停用一个源」会连它的每日签到一起停掉。
// 但这两件事的语义完全不同：
//
//	status=0  意思是「不要拿它接客户请求」（流量层面）
//	签到      意思是「去上游把这个账号的每日积分领回来」（账号层面）
//
// 停用源往往只是不想让它被调度到，账号本身还有额度、还能签到来涨积分。
// 用一个开关同时管两件事，结果就是「源一停，账号的每日积分全部白丢」，
// 而且界面上完全看不出来——签到行只会一直显示上一次的失败。
//
// 现在改为只排除「属于用户自己的源」（user_id IS NOT NULL，那是用户自建渠道，
// 不该由站内定时任务代签），协议与账号级开关各自把关：
//   - 协议必须在 relayAccountProtocols 里
//   - 账号自己的 checkin_enabled=1（在下面的入队条件里判）
//
// 流程分四段，顺序不可调换：选源入队 → 积分刷新 → 签到 → 贡献权益扫描。
// 签到后刷新积分要吃掉积分预算，所以积分任务必须先跑完才能算出 creditsLeft。
func (a *App) RelayCronRun() RelayCronSummary {
	sum := RelayCronSummary{}
	sources, err := a.relayCronLoadSources()
	if err != nil {
		return sum
	}

	now := a.Now()
	today := now.Format("2006-01-02")

	tasks := a.relayCronCollectTasks(&sum, sources, now, today)

	// 积分：按上次刷新时间排序，取前 2（最久未刷新的优先）
	sortCreditTasks(tasks.credits)
	a.relayCronRunCredits(&sum, tasks.credits)

	// 签到：按下次时间排序，取前 3（最先到的优先）
	//
	// 预算：签到成功后还会顺手打一次积分接口，那是**额外的上游请求**。
	// 必须把它计入 RelayCreditsPerRun 的剩余配额，否则单轮最多会打
	// 3（签到）+ 2（积分任务）+ 3（签到后刷新）= 8 次上游请求，
	// 既吃上游额度也更容易触发限流。这里用同一份预算记账。
	creditsLeft := RelayCreditsPerRun - minInt(len(tasks.credits), RelayCreditsPerRun)
	sortCheckinTasks(tasks.checkins)
	a.relayCronRunCheckins(&sum, tasks.checkins, now, creditsLeft)

	// 贡献权益失效扫描（2026-11-27）：
	// 需求「他上游没了的时候 / 账号没额度了，就取消他使用」。
	//
	// 放在定时任务末尾而不是每请求判定：这是「账号级状态变化」，
	// 每次请求都扫一遍贡献者表代价过高且无必要——
	// 请求路径上已有 IsOwnContributedKey 的实时判定（归属失效当次即不生效），
	// 这里只负责把 status 落库、让界面与后续扫描不再看到它。
	if n := a.SweepRevokedContribKeys(); n > 0 {
		log.Printf("贡献权益: 本轮解除 %d 个失效的贡献归属", n)
	}
	return sum
}

// SweepRevokedContribKeys 解除已失效上游的贡献归属，返回解除数量
//
// 判定「失效」的依据（两条，任一成立即解除）：
//
//	① 密钥被停用/删除：source_keys.enabled=0 或行已不存在
//	② 反代账号积分耗尽：relay_account_state.credits_remain 为 0
//
// 不解除的情况：积分未知（credits_remain IS NULL）——未知不等于耗尽，
// 贸然解除会让「还没查过积分的账号」被误判失效，用户无故失去权益。
// SweepRevokedContribKeys 解除已失效上游的贡献归属，返回解除数量
//
// 判定「失效」的依据（两条，任一成立即解除）：
//
//	① 密钥被停用/删除：source_keys.enabled=0 或行已不存在
//	② 反代账号积分耗尽：relay_account_state.credits_remain 为 0
//
// 不解除的情况：积分未知（credits_remain IS NULL）——未知不等于耗尽，
// 贸然解除会让「还没查过积分的账号」被误判失效，用户无故失去权益。
//
// 性能（审查 07 中项 14）：旧实现一条 SELECT 带**逐行相关子查询**，再对每个
// 失效行单独 UPDATE（N 次往返）。改为一次 SELECT（EXISTS 判定积分，索引可用）
// + 按原因分组的集合式 UPDATE（最多 3 条语句，WHERE id IN (...)）。
// 若某源有多个反代账号，只要存在一个积分耗尽账号即视为失效。
func (a *App) SweepRevokedContribKeys() int {
	rows, err := a.DB.Query(
		`SELECT o.id, o.source_key_id, k.enabled,
		        EXISTS(SELECT 1 FROM relay_account_state r
		                WHERE r.source_id = o.source_id
		                  AND r.credits_remain IS NOT NULL AND r.credits_remain <= 0) AS credits_exhausted
		 FROM source_key_owners o
		 LEFT JOIN source_keys k ON k.id = o.source_key_id
		 WHERE o.status = 1`)
	if err != nil {
		return 0
	}
	// 按解除原因分组：每组的 id 用一条 UPDATE ... WHERE id IN (...) 批量落库。
	byReason := map[string][]any{}
	for _, r := range rows {
		ownerID := intOf(r, "id")
		if ownerID <= 0 || intOf(r, "source_key_id") <= 0 {
			continue
		}
		reason := ""
		if _, ok := r["enabled"]; !ok || r["enabled"] == nil {
			reason = "上游密钥已删除"
		} else if intOf(r, "enabled") != 1 {
			reason = "上游密钥已停用"
		} else if intOf(r, "credits_exhausted") == 1 {
			reason = "上游账号积分已耗尽"
		}
		if reason == "" {
			continue
		}
		byReason[reason] = append(byReason[reason], ownerID)
	}
	n := 0
	for reason, ids := range byReason {
		sql := "UPDATE source_key_owners SET status = 0, revoked_at = NOW(), revoke_reason = ? " +
			"WHERE id IN (" + placeholders(len(ids)) + ") AND status = 1"
		affected, _, err := a.DB.Exec(sql, append([]any{reason}, ids...)...)
		if err == nil {
			n += int(affected)
		}
	}
	return n
}

// placeholders 生成 n 个逗号分隔的 ? 占位符（用于 IN (...) 参数化）。
func placeholders(n int) string {
	if n <= 0 {
		return ""
	}
	b := make([]byte, 0, n*2-1)
	for i := 0; i < n; i++ {
		if i > 0 {
			b = append(b, ',')
		}
		b = append(b, '?')
	}
	return string(b)
}
