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
		// 今日 token 统计读日汇总表（清空明细后仍有值，最多滞后一分钟）。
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

		// 今日消费（阶段 6：读来源切到 balance_logs_v2；金额 µ 元 → 元）
		todaySpent := 0.0
		if s.balanceLogsTable() == "balance_logs_v2" {
			if costRow, err := s.App.DB.QueryRow(
				`SELECT COALESCE(SUM(-amount_u),0) s FROM balance_logs_v2
				 WHERE user_id = ? AND type = 'consume' AND created_at >= CURDATE()`, uid); err == nil {
				todaySpent = app.MicroYuanFloat(int64OfAny(costRow, "s"))
			}
		} else if costRow, err := s.App.DB.QueryRow(
			`SELECT COALESCE(SUM(-amount),0) s FROM balance_logs
			 WHERE user_id = ? AND type = 'consume' AND created_at >= CURDATE()`, uid); err == nil {
			todaySpent = floatOfAny(costRow["s"])
		}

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

		// 余额预警：近 7 天（含今天，INTERVAL 6 DAY）日均消费 → 预计还能用几天。
		avg7 := 0.0
		if s.balanceLogsTable() == "balance_logs_v2" {
			if cr, err := s.App.DB.QueryRow(
				`SELECT COALESCE(SUM(-amount_u),0) s FROM balance_logs_v2
				 WHERE user_id = ? AND type = 'consume'
				   AND created_at >= DATE_SUB(CURDATE(), INTERVAL 6 DAY)`, uid); err == nil {
				avg7 = app.MicroYuanFloat(int64OfAny(cr, "s")) / 7
			}
		} else if cr, err := s.App.DB.QueryRow(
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
		me := map[string]any{
			"id":             uid,
			"username":       strOf(user, "username"),
			"nickname":       strOf(user, "nickname"),
			"email":          strOf(user, "email"),
			"email_verified": appInt(user, "email_verified") == 1,
			"level":          level,
			"level_name":     app.LevelName(level),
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
			"granted_balance":       moneyOf(user["granted_balance"]),
			"topped_up_balance":     app.RoundTo(balance-moneyOf(user["granted_balance"]), 6),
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
			// API 暂停状态由后端下发（api_bans 表），前端不自己推导，否则等级压缩后会误判。
			"api_banned":     appInt(user, "api_banned") == 1,
			"api_ban_reason": strOf(user, "api_ban_reason"),
			// 能力标记：创建密钥时可一次保存消费封顶/兼容/超长/dsh 偏好，
			// 且 key_quota 支持事后改每日上限。前端据此决定是否显示新控件，
			// 避免静态资源先更新、Go 进程尚未重启时用户填了却被旧后端忽略。
			"key_create_prefs": true,
		}
		// 登录来源（2026-12-11）：本次 IP / 上次 IP / 登录时间 / 是否换了地方。
		//
		// 为什么不只在管理端显示：被盗号的当事人是自己，等他发现额度被刷光时
		// 损失已经发生；用户能自查「这次登录地点变了」才有机会第一时间改密码。
		// 字段与判空口径见 userapi_loginip.go（拆出去是因为本函数已到行数死线）。
		for k, v := range loginIPFields(user) {
			me[k] = v
		}
		apiOK(w, me)

	case "overview":
		s.userOverview(w, uid)
	}
}
