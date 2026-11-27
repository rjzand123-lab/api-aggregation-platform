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
func (a *App) RelayCronRun() RelayCronSummary {
	sum := RelayCronSummary{}
	rows, err := a.DB.Query(relayCronSourceSQL())
	if err != nil {
		return sum
	}
	var sources []struct {
		ID       int
		Protocol string
		Status   int
	}
	for _, r := range rows {
		sources = append(sources, struct {
			ID       int
			Protocol string
			Status   int
		}{
			ID: intOf(r, "id"), Protocol: strOf(r, "protocol"), Status: intOf(r, "status"),
		})
	}

	now := a.Now()
	today := now.Format("2006-01-02")

	// 账号维度去重：同一账号配了多把密钥只处理一次
	seen := map[string]bool{}

	var creditTasks []creditTask
	var checkinTasks []checkinTask

	// 积分刷新间隔（秒）：本轮统一取值，避免循环内反复读 settings
	creditsTTL := a.RelayCreditsTTLSeconds()

	for _, src := range sources {
		// 源已停用：只跳过**积分刷新**，签到照做。
		//
		// 为什么区别对待：积分刷新是为了让后台显示「这号还剩多少」，
		// 停用的源不再接流量，余额数字不急着更新（省上游请求）；
		// 而签到是**收益动作**，停了就是真金白银的损失。
		srcActive := src.Status == 1
		for _, acc := range a.RelayAccountKeys(src.ID, src.Protocol) {
			once := itoa(acc.SourceID) + "|" + acc.AccountKey
			if seen[once] {
				continue
			}
			seen[once] = true
			sum.Accounts++

			st := a.RelayStateGet(acc.SourceID, acc.AccountKey)

			// 首次发现该账号：默认开启全天随机签到
			//
			// 注意这里是「首次发现」而不是「每次同步」：状态行已存在时绝不覆盖
			// 用户的开关（st.Protocol != "" 走下面的 else 分支）。
			if st.Protocol == "" {
				next := RelayScheduleNext(now.Unix(), "00:00", "23:59", a.Loc())
				_ = a.RelayStateUpsert(acc.SourceID, acc.AccountKey, map[string]any{
					"protocol":        src.Protocol,
					"checkin_enabled": 1,
					"checkin_start":   "00:00",
					"checkin_end":     "23:59",
					"next_checkin_at": next,
				})
				st = a.RelayStateGet(acc.SourceID, acc.AccountKey)
			} else if st.Protocol != src.Protocol {
				_ = a.RelayStateUpsert(acc.SourceID, acc.AccountKey, map[string]any{
					"protocol": src.Protocol,
				})
			}

			// 积分刷新任务（源停用时跳过：不再接流量，余额不急着更新）
			at := int64(0)
			if st.CreditsAt != nil {
				at = *st.CreditsAt
			}
			if srcActive && (at <= 0 || now.Unix()-at >= int64(creditsTTL)) {
				creditTasks = append(creditTasks, creditTask{
					sid: acc.SourceID, at: at, keyID: acc.KeyID,
					protocol: acc.Protocol, key: acc.AccountKey, plain: acc.Plain,
				})
			}

			// 到点签到任务（**不看源 status**：签到是收益动作，停用源也该继续领）
			if st.CheckinEnabled == 1 && st.NextCheckinAt != nil &&
				*st.NextCheckinAt > 0 && *st.NextCheckinAt <= now.Unix() &&
				st.LastCheckinDate != today {
				checkinTasks = append(checkinTasks, checkinTask{
					sid: acc.SourceID, next: *st.NextCheckinAt, keyID: acc.KeyID,
					protocol: acc.Protocol, key: acc.AccountKey, plain: acc.Plain,
					start: st.CheckinStart, end: st.CheckinEnd,
				})
			}
		}
	}

	// 积分：按上次刷新时间排序，取前 2（最久未刷新的优先）
	sortCreditTasks(creditTasks)
	for i := 0; i < len(creditTasks) && i < RelayCreditsPerRun; i++ {
		t := creditTasks[i]
		r := a.RelayAccountCredits(t.protocol, t.plain, t.keyID)
		if r.OK {
			// 只带非 nil 的字段：Total/Consumed/Ratio 是指针，某些渠道（Trae）
			// 只返回 remain。把 nil 指针塞进 map 会被拼成字面量 '<nil>'，
			// MySQL 报 error 1366 Incorrect decimal value 整条 UPDATE 失败。
			cv := map[string]any{"remain": r.Remain}
			if r.Total != nil {
				cv["total"] = *r.Total
			}
			if r.Consumed != nil {
				cv["consumed"] = *r.Consumed
			}
			if r.Ratio != nil {
				cv["ratio"] = *r.Ratio
			}
			// 套餐明细一并缓存：后台列表与弹窗都读这份缓存，缺了它
			// 就只能显示合计数字（WorkBuddy 明明有多个套餐）
			if len(r.Packages) > 0 {
				cv["packages"] = r.Packages
			}
			// 不再丢弃写库错误：失败要计入 Failed，否则日志报「成功」而库里没变
			if e := a.RelayStateSaveCredits(t.sid, t.key, cv, ""); e != nil {
				log.Printf("积分保存失败 sid=%d: %v", t.sid, e)
				sum.CreditsFailed++
				continue
			}
			sum.Credits++
		} else {
			_ = a.RelayStateSaveCredits(t.sid, t.key, nil, r.Error)
			sum.CreditsFailed++
		}
	}

	// 签到：按下次时间排序，取前 3（最先到的优先）
	//
	// 预算：签到成功后还会顺手打一次积分接口，那是**额外的上游请求**。
	// 必须把它计入 RelayCreditsPerRun 的剩余配额，否则单轮最多会打
	// 3（签到）+ 2（积分任务）+ 3（签到后刷新）= 8 次上游请求，
	// 既吃上游额度也更容易触发限流。这里用同一份预算记账。
	creditsLeft := RelayCreditsPerRun - minInt(len(creditTasks), RelayCreditsPerRun)
	sortCheckinTasks(checkinTasks)
	for i := 0; i < len(checkinTasks) && i < RelayCheckinPerRun; i++ {
		t := checkinTasks[i]
		// 跨进程抢占：与备用站共用同一张表时，这里保证「同一账号今天只签一次」。
		// 入队条件在 Go 侧已判过一遍，但两个进程会同时判成「该签」，
		// 必须在库层面用原子 UPDATE 决出唯一赢家（见 RelayCheckinClaim）。
		if !a.RelayCheckinClaim(t.sid, t.key, now.Unix()) {
			continue
		}
		r := a.RelayAccountCheckin(t.protocol, t.plain, t.keyID)

		// 已了结 → 下一个自然日窗口内随机；
		// 失败 → 按**连续失败次数**指数退避（30s 起，30min 封顶）。
		//
		// 为什么不是固定 30 分钟：上游 9074「没抢到名额」往往几分钟内就能
		// 再抢，固定等半小时等于把当日窗口让给别人。详见 relayschedule.go。
		settled := RelayCheckinSettled(r.State)
		var next int64
		if settled {
			next = RelayScheduleNextDay(now.Unix(), t.start, t.end, a.Loc())
		} else {
			// 用**本次失败之前**的次数算退避：本次失败会被 SaveCheckin +1，
			// 若先写后算，第一次失败就会被当成第二次（起步 60s 而非 30s）。
			next = RelayScheduleRetry(now.Unix(), t.start, t.end, a.Loc(),
				a.relayCheckinFailures(t.sid, t.key)+1)
		}
		// 失败时 last_checkin_date 会被写成 NULL（见 RelayStateSaveCheckin），
		// 于是今天仍可重试——这正是「失败后退避重试」能生效的前提。
		_ = a.RelayStateSaveCheckin(t.sid, t.key, r.State, r.Message, &next)

		if r.State == "claimed" || r.State == "already" {
			sum.Checkin++
			// 签到可能刚发放积分：立刻刷新，让账号旁边的数字当场恢复。
			// 只有在本轮积分预算还有余量时才打，避免超出上游调用预算。
			if creditsLeft > 0 {
				cr := a.RelayAccountCredits(t.protocol, t.plain, t.keyID)
				creditsLeft--
				if cr.OK {
					cv := map[string]any{
						"remain":   cr.Remain,
						"total":    cr.Total,
						"consumed": cr.Consumed,
						"ratio":    cr.Ratio,
					}
					if len(cr.Packages) > 0 {
						cv["packages"] = cr.Packages
					}
					_ = a.RelayStateSaveCredits(t.sid, t.key, cv, "")
				}
			}
		} else {
			sum.CheckinFailed++
		}
	}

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
func (a *App) SweepRevokedContribKeys() int {
	rows, err := a.DB.Query(
		`SELECT o.source_key_id, o.source_id, k.enabled,
		        (SELECT r.credits_remain FROM relay_account_state r
		          WHERE r.source_id = o.source_id LIMIT 1) AS credits_remain
		 FROM source_key_owners o
		 LEFT JOIN source_keys k ON k.id = o.source_key_id
		 WHERE o.status = 1`)
	if err != nil {
		return 0
	}
	n := 0
	for _, r := range rows {
		keyID := intOf(r, "source_key_id")
		if keyID <= 0 {
			continue
		}
		reason := ""
		// ① 密钥不存在或已停用
		if _, ok := r["enabled"]; !ok || r["enabled"] == nil {
			reason = "上游密钥已删除"
		} else if intOf(r, "enabled") != 1 {
			reason = "上游密钥已停用"
		} else if v, ok := r["credits_remain"]; ok && v != nil && floatOf(r, "credits_remain") <= 0 {
			// ② 积分明确为 0（NULL 表示未知，不解除）
			reason = "上游账号积分已耗尽"
		}
		if reason == "" {
			continue
		}
		if err := a.RevokeKeyOwner(keyID, reason); err == nil {
			n++
		}
	}
	return n
}
