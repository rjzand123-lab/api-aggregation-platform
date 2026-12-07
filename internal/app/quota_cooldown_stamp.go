// 额度冷却的「建立时刻」标记（2026-12-05 修复）。
//
// ## 问题
//
// quotaCooldownForAccount 此前只要 relay_account_state.credits_remain > 0
// 就认定「积分已恢复」，立刻 QuotaCooldownClear 清掉刚写的 qcd。
//
// 但 credits_remain 是后台定时查询的**缓存值**，不是实时余额：上游已经
// 明确回 14018「额度已用尽」时，缓存可能仍显示有余额。于是形成死循环：
//
//	上游 429 code=14018 → 写 qcd 86400s → 下一轮缓存说还有额度 → 清 qcd
//	→ 再打同一个已空账号 → 又 14018 → ……
//
// 生产实证（2026-12-05 18:05–18:36）：request_logs 87409/87422/87423/87426
// 四条请求各耗时约 55 秒（SourceKeyRetryMax 预算耗尽），运行日志里
// 「额度耗尽(429)」出现 222 次，前端表现为对话卡住不返回。
//
// ## 修复
//
// 写冷却时同时记录建立时刻 qcd_at:<keyID>；只有「冷却建立**之后**刷新过
// 积分且 >0」才算证据充分、允许清除。缓存值早于冷却建立 = 不足为证，
// 继续冷却（该账号下一次积分刷新若确有余额，会立即解除）。
//
// 这与 2026-12-04「签到拿到积分立即恢复」的需求不冲突：签到成功会刷新
// credits_at，落在冷却建立之后，照样能立刻解除。
//
// ## 本文件职责
//
// 额度冷却的「判定与标记」整体归这里，与 cooldown_auth_scope.go（认证失败
// 冷却范围）分开：
//   - 建立时刻标记的读写（MarkStamp / MarkedAt / ClearStamp）
//   - 缓存积分是否足以证明冷却失效（quotaCreditsFreshAfterMark）
//   - 额度冷却是否仍应拦住请求（quotaCooldownForAccount）
//
// quotaCooldownForAccount 原在 cooldown_auth_scope.go，加入证据性判定后
// 该文件超 200 行目标线；两者职责不同（一个管 401/403 的源级范围，
// 一个管额度冷却的账号级判定），故按职责拆到此处。
package app

import "log"

// quotaCooldownStampKey 额度冷却建立时刻的 Redis 键
func quotaCooldownStampKey(keyID int) string { return "qcd_at:" + Itoa(keyID) }

// QuotaCooldownMarkStamp 记录额度冷却的建立时刻
//
// 必须与 qcd 写入成对出现（见 QuotaCooldownMark / LongRateLimitMark），
// TTL 取同一个 sec：冷却到期时两者一起消失，不会留下孤立标记。
func (a *App) QuotaCooldownMarkStamp(keyID, sec int) {
	if keyID <= 0 || a.Redis == nil {
		return
	}
	if sec < 1 {
		sec = 1
	}
	a.Redis.SetEX(quotaCooldownStampKey(keyID), sec, Itoa(int(a.Now().Unix())))
}

// QuotaCooldownMarkedAt 该密钥额度冷却的建立时刻（unix 秒，0 = 无标记）
//
// 返回 0 表示查不到标记：可能是改造前写入的旧冷却键（升级瞬间仍在冷却中），
// 或 Redis 曾重启。调用方按「证据不足」处理，不据此清除冷却。
func (a *App) QuotaCooldownMarkedAt(keyID int) int {
	if keyID <= 0 || a.Redis == nil {
		return 0
	}
	raw, err := a.Redis.Get(quotaCooldownStampKey(keyID))
	if err != nil || raw == "" {
		return 0
	}
	return atoiSafe(raw)
}

// QuotaCooldownClearStamp 清除建立时刻（与 QuotaCooldownClear 配对调用）
func (a *App) QuotaCooldownClearStamp(keyID int) {
	if keyID <= 0 || a.Redis == nil {
		return
	}
	a.Redis.Del(quotaCooldownStampKey(keyID))
}

// quotaCreditsFreshAfterMark 缓存里的积分余额是否**足以证明**冷却已失效
//
// 判据：缓存的积分刷新时刻 credits_at 必须晚于冷却建立时刻 qcd_at。
// 早于（或等于）冷却建立 = 这份余额是上游拒绝**之前**的旧数据，
// 不能用来推翻「额度已用尽」这个上游事实。
//
// 无标记（markedAt=0）一律返回 false：宁可让一个真恢复的账号多等一次
// 积分刷新周期（约 1 分钟），也不要拿过期缓存反复空打已空账号——
// 后者正是本次修复针对的故障。
func (a *App) quotaCreditsFreshAfterMark(keyID int, st RelayState) bool {
	if st.CreditsAt == nil || *st.CreditsAt <= 0 {
		return false
	}
	markedAt := a.QuotaCooldownMarkedAt(keyID)
	if markedAt <= 0 {
		log.Printf("额度冷却: key=%d 无建立时刻标记，缓存积分不作为恢复证据，继续冷却", keyID)
		return false
	}
	if *st.CreditsAt <= int64(markedAt) {
		log.Printf("额度冷却: key=%d 缓存积分刷新于 %d，早于冷却建立 %d，不作为恢复证据",
			keyID, *st.CreditsAt, markedAt)
		return false
	}
	return true
}
// quotaCooldownForAccount 该账号的额度冷却是否仍应拦住请求
//
// 与单纯的 QuotaCooldownActive 不同：反代账号的积分一旦恢复（签到成功），
// 立即清除 qcd 并放行，避免“签到拿到额度了，却还要等 24 小时”。
//
// 返回 (active, retrySec)：
//   - active=true：仍应跳过，retrySec 为建议的 Retry-After
//   - active=false：不应跳过
func (a *App) quotaCooldownForAccount(src, sk map[string]any) (bool, int) {
	if a == nil || sk == nil {
		return false, 0
	}
	keyID := intOf(sk, "id")
	if !a.QuotaCooldownActive(keyID) {
		return false, 0
	}
	if src != nil {
		if st, ok := a.relayStateOf(src, sk); ok && st.CreditsRemain != nil {
			// 积分已经恢复（签到成功/充值到账）：qcd 是过期状态，立即清除。
			//
			// 2026-12-05 修复：**光有余额不够，还要证明余额是新的**——
			// credits_remain 是缓存值，上游已回「额度已用尽」时它可能仍显示
			// 有余额，于是「写冷却→缓存说有钱→清冷却→再打已空账号」死循环。
			// 完整实证见 quota_cooldown_stamp.go 文件头。
			if *st.CreditsRemain > 0 {
				if !a.quotaCreditsFreshAfterMark(keyID, st) {
					// 余额是旧数据，不足为证：按「仍在冷却」继续拦。
					sec := a.QuotaCooldownRemaining(keyID)
					if sec <= 0 {
						sec = 60
					}
					return true, sec
				}
				a.QuotaCooldownClear(keyID)
				a.QuotaCooldownClearStamp(keyID)
				return false, 0
			}
			if sec := a.RelayCreditRecover(src, st, a.Now()); sec > 0 {
				return true, sec
			}
		}
	}
	sec := a.QuotaCooldownRemaining(keyID)
	if sec <= 0 {
		sec = 60
	}
	return true, sec
}
