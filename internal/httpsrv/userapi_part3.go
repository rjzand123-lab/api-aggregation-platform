// 本文件由 userapi.go 按职责拆分而来（原文件超 200 行硬上限）。
package httpsrv

import (
	"aiapigo/internal/app"
	"net/http"
)

// userProfile 个人信息与统计
func (s *Server) userProfile(w http.ResponseWriter, r *http.Request, route string, sess *session, user map[string]any) {
	uid := appInt(user, "id")

	switch route {
	case "me":
		// 今日 token 统计：读日汇总表（清空明细后今日数字仍在，只滞后一分钟）
		// today_tokens 就是**额度口径**（2026-12-07 定稿）：prompt + completion。
		//
		// 曾经这里额外给一个「计费 token」（未命中 + 输出 + 缓存/10）用于解释
		// 「额度 1000 万、用量 2700 万」的假象。现在额度就是 token 总数
		// （缓存命中不打折，见 app/billing_tokens.go 的 tokenPlanCacheDivisor），
		// 两个口径合一，所以那个字段已删除。
		//
		// 注意它来自日汇总表（按「日期×用户×源」聚合，不带模型维度），
		// 跨模型倍率无法在这里还原；权威扣减量是额度包的 token_used。
		row, _ := s.App.DB.QueryRow(
			`SELECT COALESCE(SUM(prompt_tokens),0) p, COALESCE(SUM(cached_tokens),0) cached,
			        COALESCE(SUM(completion_tokens),0) c,
			        COALESCE(SUM(ok_n),0) ok_n, COALESCE(SUM(fail_n),0) fail_n
			 FROM usage_daily WHERE user_id = ? AND day = CURDATE()`, uid)
		prompt := intOfAny(row, "p")
		cached := intOfAny(row, "cached")
		completion := intOfAny(row, "c")
		// 今日请求数含失败：用户关心的是「我发了多少次」，不是「成功几次」
		usedToday := intOfAny(row, "ok_n") + intOfAny(row, "fail_n")

		// 今日消费
		costRow, _ := s.App.DB.QueryRow(
			`SELECT COALESCE(SUM(-amount),0) s FROM balance_logs
			 WHERE user_id = ? AND type = 'consume' AND created_at >= CURDATE()`, uid)
		todaySpent := floatOfAny(costRow["s"])

		keyCount := 0
		if kr, err := s.App.DB.QueryRow("SELECT COUNT(*) c FROM client_keys WHERE user_id = ?", uid); err == nil {
			keyCount = intOfAny(kr, "c")
		}

		hitRate := 0.0
		if prompt > 0 {
			hitRate = app.RoundTo(float64(cached)/float64(prompt)*100, 1)
		}

		// 「不上报缓存」的输入量（2026-12-11）：只用于解释命中率，
		// 不参与扣费。口径见 userapi_cachecoverage.go。
		unreported := s.userCacheCoverage(uid)
		cacheUnreported := unreported.prompt
		cacheUnreportedMiss := app.MaxInt(0, unreported.prompt-unreported.cached)
		reportedPrompt := app.MaxInt(0, prompt-cacheUnreported)
		reportedCached := app.MaxInt(0, cached-unreported.cached)
		reportedHitRate := 0.0
		if reportedPrompt > 0 {
			reportedHitRate = app.RoundTo(float64(reportedCached)/float64(reportedPrompt)*100, 1)
		}

		// 余额预警（2026-11-24 第7条）：近 7 天平均日消费 → 预计还能用几天。
		//
		// 为什么用 7 天均值而不是「今天消费」：单日波动太大（周末不调用、
		// 某天大任务），用今天推算会让预警数字天天跳；7 天均值更稳定。
		// 口径与 overview 的消费来源一致（balance_logs 的 consume 流水），
		// 避免「预警算出来的钱」与「钱包页看到的消费」对不上。
		//
		// 窗口必须是「含今天在内的 7 个自然日」= INTERVAL 6 DAY。
		// 写成 INTERVAL 7 DAY 时，条件覆盖的是 7 天前 00:00 至今，实际是 8 天，
		// 却仍除以 7，日均会被系统性放大 → days_left 偏小 → 用户看到偏悲观的
		// 「还能用几天」。overview 的消费曲线用的是 INTERVAL 6 DAY，这里必须对齐。
		avg7 := 0.0
		if cr, err := s.App.DB.QueryRow(
			`SELECT COALESCE(SUM(-amount),0) s FROM balance_logs
			 WHERE user_id = ? AND type = 'consume'
			   AND created_at >= DATE_SUB(CURDATE(), INTERVAL 6 DAY)`, uid); err == nil {
			// 金额一律走 moneyOf：floatOfAny 会吞掉负号（见 overview 里的同类注释），
			// 一旦有人把 SUM(-amount) 改成 SUM(amount)，扣费就会被读成收入。
			avg7 = moneyOf(cr["s"]) / 7
		}
		balance := moneyOf(user["balance"])
		// 预计可用天数：日均消费为 0（还没用过）时不推算，返回 -1 表示「无法预估」
		daysLeft := -1.0
		if avg7 > 0 {
			daysLeft = app.RoundTo(balance/avg7, 1)
		}

		level := appInt(user, "level")
		// 可建密钥档位（2026-12-08）：等级恒为一后，用户真正关心的是
		// 「我能建多高的密钥」，而不是一个恒为「付费」的等级名。
		keyTier := s.App.KeyTierLevelOf(uid)
		apiOK(w, map[string]any{
			"id":         uid,
			"username":   strOf(user, "username"),
			"level":      level,
			"level_name": app.LevelName(level),
			// key_tier_level / key_tier_name：概览页据此告诉用户
			// 「你能建多高档的密钥、更高的要买包」
			"key_tier_level": keyTier,
			"key_tier_name":  app.TierName(keyTier),
			// 额外额度（用户端展示）：只暴露「能用什么、还剩多少」，
			// 不暴露内部 id 与扣费模式原始枚举（用 name 文案代替）
			"extra": s.selfGrantView(r, uid),
			// 可建密钥的档位掩码：等级 ∪ 有效额外额度。
			// 前端建密钥弹窗据此渲染复选框——不返回这个字段的话，
			// 用户明明有额外档位却看不到那几个勾选框（前端只有 KeyTiers 的
			// 纯等级掩码可用），功能等于对用户不可见。
			"tier_mask": s.App.EffectiveUserTierMaskFor(uid, level),
			// 等级结算机制说明：由后端下发而不是前端硬编码，
			// 这样调价/调倍率时只改一处，用户看到的永远与后端一致
			"billing": s.levelBillingDoc(r),
			"keys":    keyCount,
			// 今日请求数：原先是 ClientUsedToday(0) 占位（恒为「0 号密钥」的计数，
			// 对用户永远是 0）。改读日汇总表，口径与「今日 Token」一致，
			// 且清空明细后依然有值。
			"used_today":     usedToday,
			"today_cached":   cached,
			"today_uncached": app.MaxInt(0, prompt-cached),
			// 输出 token（2026-11-24）：概览页「命中率卡片」要分三项展示
			// 命中/未命中/输出。此前只回了总量，前端只能拿「总量-输入」倒推，
			// 一旦口径有偏差就会显示错误数字——显式回传，前端不再自己算。
			"today_completion": completion,
			"today_hit_rate":   hitRate,
			// 以下字段只服务于「命中率为什么是这个数」的解释，
			// 不改变 today_cached / today_uncached 的既有含义。
			// cache_unreported_input：上游未提供缓存明细的输入 token；
			// reported_prompt：扣除这部分后、可统计缓存的输入 token；
			// reported_hit_rate：只在可统计范围内计算的命中率。
			"cache_unreported_input": cacheUnreported,
			// 其中计入「未命中」的部分：若该渠道将来也上报缓存，
			// 已上报的命中量不应再被说成「无法判断」。
			"cache_unreported_miss": cacheUnreportedMiss,
			"reported_prompt":       reportedPrompt,
			"reported_hit_rate":     reportedHitRate,
			"today_spent":           todaySpent,
			"today_tokens":          prompt + completion,
			"balance":               floatOfAny(user["balance"]),
			"granted_balance":       floatOfAny(user["granted_balance"]),
			// 反代权限：等级>=4 或持有有效反代额度（额度用完自动变 false）
			"can_relay": s.App.UserRelayAllowed(uid),
			// is_contributor：是否贡献者（决定密钥档位里「专享」那一项是否显示）。
			//
			// 专享由贡献者身份派生（见 app.TierExclusiveBit），前端必须知道
			// 该不该把「专享」渲染成只读已勾——不下发的话，贡献者看不到自己
			// 本该有的档位，会以为权益丢了。
			"is_contributor": appInt(user, "is_contributor") == 1,
			// can_create_relay：能否创建**自己的反代渠道源**（需管理员开通 relay_enabled）。
			// 与 can_relay 是两个语义：can_relay 是「能用反代密钥消费」，
			// 本字段是「能建反代源（托管自己的上游账号）」。前端据此显示/隐藏入口。
			"can_create_relay": s.App.UserCanCreateRelaySource(uid),
			// 具体被授权的反代渠道（前端据此只渲染这些协议选项，
			// 而不是让用户看到一个选了就报 403 的假选项）
			"relay_protocols": s.App.UserRelayProtocols(uid),
			// 余额预警（第7条）：近 7 天日均消费 + 预计可用天数
			// days_left = -1 表示「无法预估」（近 7 天没有消费记录）
			"avg_spent_7d": app.RoundTo(avg7, 4),
			"days_left":    daysLeft,
			// API 暂停状态（2026-12-09）：概览页据此显示「权限已暂停」并给出原因。
			//
			// 必须由后端下发：前端曾经自己算 `level < 2` 当作「被锁定」，
			// 等级压成「免费 / 付费」两级后这个判据对**所有付费用户**恒成立，
			// 于是每个人打开概览页都看到「账号已锁定，暂时无法调用」——
			// 实际一次都没被处罚过。判定权只能留在后端（api_bans 表）。
			"api_banned":     appInt(user, "api_banned") == 1,
			"api_ban_reason": strOf(user, "api_ban_reason"),
			// 能力标记：创建密钥时可一次保存消费封顶/兼容/超长/dsh 偏好，
			// 且 key_quota 支持事后改每日上限。前端据此决定是否显示新控件，
			// 避免静态资源先更新、Go 进程尚未重启时用户填了却被旧后端忽略。
			"key_create_prefs": true,
		})

	case "overview":
		// 近 7 天用量：读日汇总表（usage_daily），不再聚合 request_logs 明细。
		//
		// 为什么必须换源：明细被管理员清理后，用户这边近 7 天曲线会整片空白，
		// 而「我用过多少」属于用户侧的历史事实，不该因为后台清日志而消失。
		// 汇总表按 (day, user_id, source_id) 存，这里按 user_id 过滤后按天求和，
		// 因此仍然**只包含该用户自己**的数据（水平隔离由 SQL 条件保证）。
		rows, _ := s.App.DB.Query(
			`SELECT day d, COALESCE(SUM(ok_n),0) req,
			        COALESCE(SUM(prompt_tokens + completion_tokens),0) tok,
			        COALESCE(SUM(cached_tokens),0) cached,
			        COALESCE(SUM(prompt_tokens),0) prompt
			 FROM usage_daily
			 WHERE user_id = ? AND day >= DATE_SUB(CURDATE(), INTERVAL 6 DAY)
			 GROUP BY day ORDER BY d ASC`, uid)
		useByDay := map[string]map[string]any{}
		for _, row := range rows {
			useByDay[strOf(row, "d")] = row
		}
		// 消费仍读 balance_logs：它是计费流水的权威来源，本来就不随日志清理删除，
		// 且金额只有这一份，不另存副本以免与账目对不上。
		costRows, _ := s.App.DB.Query(
			`SELECT DATE(created_at) d, COALESCE(SUM(-amount),0) cost FROM balance_logs
			 WHERE user_id = ? AND type = 'consume' AND created_at >= DATE_SUB(CURDATE(), INTERVAL 6 DAY)
			 GROUP BY DATE(created_at)`, uid)
		costByDay := map[string]float64{}
		for _, row := range costRows {
			// 金额必须用 moneyOf（strconv.ParseFloat）而不是 floatOfAny：
			// floatOfAny 遇 '-' 直接跳过符号，把负数读成正数。
			// 当前 SQL 写的是 SUM(-amount)（已是正数）所以暂未出错，
			// 但只要有人把表达式改成 SUM(amount)，扣费就会变成「收入」。
			costByDay[strOf(row, "d")] = moneyOf(row["cost"])
		}
		// 近 7 天（含今天）逐日填充，缺失日补零
		now := s.App.Now()
		days := make([]map[string]any, 0, 7)
		for i := 6; i >= 0; i-- {
			d := now.AddDate(0, 0, -i).Format("2006-01-02")
			u := useByDay[d]
			days = append(days, map[string]any{
				"date":     d,
				"requests": intOfAny(u, "req"),
				"tokens":   intOfAny(u, "tok"),
				"cached":   intOfAny(u, "cached"),
				"prompt":   intOfAny(u, "prompt"),
				// 输入·未命中 = 输入 - 命中（下限 0，防脏数据为负）。
				// 前端图表按「命中/未命中/输出」三条线画，与后台看板口径一致。
				"uncached":   app.MaxInt(0, intOfAny(u, "prompt")-intOfAny(u, "cached")),
				"completion": intOfAny(u, "tok") - intOfAny(u, "prompt"),
				"cost":       costByDay[d],
			})
		}
		apiOK(w, map[string]any{
			"days":       days,
			"model_rank": s.userModelRank(uid, 7, 6),
			"recent":     s.userRecentCalls(uid, 8),
		})
	}
}
