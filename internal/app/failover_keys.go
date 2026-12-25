// 源内密钥的候选准备：洗牌、共享号优先、会话粘性锁定、跳过判定（与发请求严格分开）。
// 豁免：205 行——prepareKeyCandidates 是单个长函数，拆开要把多组状态一路传参。
package app

import "log"

// keyAccountKey 账号公开标识（account_key 缺失时用 source_keys.id 派生，仅调度/审计展示）。
func keyAccountKey(sk map[string]any) string {
	if sk == nil {
		return ""
	}
	if k := strOf(sk, "account_key"); k != "" {
		return k
	}
	if id := intOf(sk, "id"); id > 0 {
		return "sk:" + Itoa(id)
	}
	return ""
}

// keySkipState 本轮跳过的统计（用于失败文案与 Retry-After 计算）
type keySkipState struct {
	candTotal    int // 本轮候选密钥总数（判定「全部」用，见 allNoCreditOrQuota）
	skipCnt      int // 跳过的密钥总数
	skipDegraded int // 因连续失败降级
	skipCooling  int // 因限流冷却
	skipNoCredit int // 因积分用完
	skipBusy     int // 因密钥独占被占用
	quotaHits    int // 撞「今日额度耗尽」的密钥数
}

// keyCandidates 本轮候选：洗牌后的顺序 + 会话锁定信息
type keyCandidates struct {
	shuffled    []map[string]any
	boundKeyID  int // 会话绑定的密钥 id（0=未绑定）
	lockedKeyID int // 被严格锁定成单把的密钥 id（0=未锁定）
}

// prepareKeyCandidates 洗牌并应用共享号优先/会话粘性锁定。
// 共享号在洗牌后排到最前；锁定规则与普通号相同。
// 其余情况：已绑定 → 严格锁定该账号；未绑定 → 保持洗牌顺序。
// 额度/积分耗尽/限流冷却时解绑（见下方各分支）；锁定账号豁免密钥独占租约。
func (a *App) prepareKeyCandidates(src map[string]any, keys []map[string]any, bctx bindCtx) keyCandidates {
	shuffled := make([]map[string]any, len(keys))
	copy(shuffled, keys)
	if len(shuffled) > 1 {
		shuffleMaps(shuffled)
	}

	// 共享号优先：在洗牌之后、贡献者自有账号之前（自有账号由 prioritizeOwnKeys 再提最前）。
	shuffled = prioritizeSharedKeys(shuffled)

	// 贡献者自有账号优先（洗牌之后）：用自己的账号是花钱换的权益，不能被随机与粘性盖过。
	if bctx.UserID > 0 {
		if own := a.OwnContributedKeyIDs(bctx.UserID); len(own) > 0 {
			shuffled = prioritizeOwnKeys(shuffled, own)
		}
	}

	var c keyCandidates
	c.shuffled = shuffled
	if !bctx.Affinity || bctx.Fingerprint == "" || bctx.SkipSessionLock {
		return c
	}
	// 优先用全局会话绑定里的账号（属于本源才用；不属于则退回旧键查询，语义同改造前）。
	if br := bctx.BoundRoute; br.Valid() && br.SourceID == bctx.SourceID {
		// 账号层与选源层共用同一「新会话」判定（boundKeyForRequest → ShouldTreatAsNewSession，
		// 开关 account_session_guard）。
		c.boundKeyID = a.boundKeyForRequest(br, bctx.MsgCount)
	} else {
		c.boundKeyID = a.SessionBindGet(bctx.ClientKeyID, bctx.SourceID, bctx.Fingerprint, bctx.MsgCount)
	}
	if c.boundKeyID > 0 {
		// 绑定的密钥今日额度已耗尽：长冷却，当天不可能恢复 → 不锁定，
		// 换用同源其它账号。否则本会话会一直拿到「今日额度已用完」。
		if sk := findKeyByID(keys, c.boundKeyID); sk != nil {
			if active, _ := a.quotaCooldownForAccount(src, sk); active {
				log.Printf("会话粘性: key=%d src=%d fp=%s 绑定的 key=%d 今日额度已耗尽，解绑改选其它账号",
					bctx.ClientKeyID, bctx.SourceID, TruncRunes(bctx.Fingerprint, 8), c.boundKeyID)
				c.boundKeyID = 0
				return c
			}
		}
		// 绑定 key 的积分用完必须解绑：否则 orderKeysBySession 只留它 → 被 keySkippable 跳过
		// → 一个账号的问题被放大成整源不可用（线上 2026-11-28 实证）。额度耗尽同理。
		if src != nil {
			if sk := findKeyByID(keys, c.boundKeyID); sk != nil {
				if st, ok := a.relayStateOf(src, sk); ok {
					if sec := a.RelayCreditRecover(src, st, a.Now()); sec > 0 {
						log.Printf("会话粘性: key=%d src=%d fp=%s 绑定的 key=%d 积分已用完（%s后恢复），解绑改选其它账号",
							bctx.ClientKeyID, bctx.SourceID, TruncRunes(bctx.Fingerprint, 8),
							c.boundKeyID, cooldownWaitText(sec))
						c.boundKeyID = 0
						return c
					}
				}
			}
		}
		// 绑定 key 限流冷却中：本轮不锁定（否则候选只留它 → 被跳过 → 整会话 429 空等）。
		// 换同源其它账号，60 秒后该号自然恢复（2026-12-01 实证）。
		if a.KeyCooldownActive(c.boundKeyID) {
			log.Printf("会话粘性: key=%d src=%d fp=%s 绑定的 key=%d 正在限流冷却，本轮不锁定，改用同源其它账号",
				bctx.ClientKeyID, bctx.SourceID, TruncRunes(bctx.Fingerprint, 8), c.boundKeyID)
			return c
		}
		// 共享号与普通号同等参与会话粘性（2026-12-19）：选中后固定使用，
		// 不再每轮在共享号里随机换。
		if locked := orderKeysBySession(shuffled, c.boundKeyID); locked != nil {
			c.shuffled = locked
			c.lockedKeyID = c.boundKeyID
		}
		// locked == nil：绑定的密钥已不在候选（被停用/删除）→
		// 保持洗牌顺序重新挑一把，成功后覆盖绑定（见 SessionBindSet）。
	}
	// 诊断日志（2026-11-23）：用户反馈「开了粘性仍偶尔换账号」，需要能区分
	// 「未绑定→随机挑」「绑定的密钥被跳过→顺位换人」两种情形。
	// 只在粘性开启时输出（粘性关闭时这行毫无意义且会刷屏）。
	hit := "否"
	if c.boundKeyID > 0 && len(c.shuffled) > 0 && intOf(c.shuffled[0], "id") == c.boundKeyID {
		hit = "是"
	}
	lockTxt := "否"
	if c.lockedKeyID > 0 {
		lockTxt = "是"
	}
	// 走项目统一 DEBUG 开关（默认关，缺陷 #9）：这行是每请求一次、带全局锁
	// 与 write(2) 的热路径日志，常态必须静音。上面几条「解绑」日志属异常路径，保留。
	if DebugOn() {
		log.Printf("会话粘性: key=%d src=%d fp=%s msgs=%d bound=%d 命中=%s 锁定=%s 首选=%d 候选=%d",
			bctx.ClientKeyID, bctx.SourceID, TruncRunes(bctx.Fingerprint, 8),
			bctx.MsgCount, c.boundKeyID, hit, lockTxt, firstKeyID(c.shuffled), len(c.shuffled))
	}
	return c
}

// prioritizeOwnKeys 把自有密钥稳定提到队首（其余保持洗牌后的相对顺序）；空 own 原样返回。
func prioritizeOwnKeys(keys []map[string]any, own map[int]bool) []map[string]any {
	if len(own) == 0 || len(keys) == 0 {
		return keys
	}
	out := make([]map[string]any, 0, len(keys))
	for _, k := range keys {
		if own[intOf(k, "id")] {
			out = append(out, k)
		}
	}
	// 一把自有密钥都不在候选里：原样返回，不做无意义的重排
	if len(out) == 0 {
		return keys
	}
	for _, k := range keys {
		if !own[intOf(k, "id")] {
			out = append(out, k)
		}
	}
	return out
}
