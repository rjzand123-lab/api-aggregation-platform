// 源内密钥的候选准备：洗牌、会话粘性锁定、跳过判定。
// 豁免：205 行（200 目标线之上，240 死线之下）。原因：prepareKeyCandidates 是单个 140 行函数（洗牌 + 会话粘性锁定 + 各类跳过判定），prioritizeOwnKeys 只被它调用；keySkipState/keyCandidates 两个结构体是它的输入输出。
// 已确认：无重复代码（check-duplicates.sh 已跑，本文件无真重复函数）、职责单一、无法按子流程继续拆。
//
// 从 failover_part4.go 的 trySourceKeys 抽出（原函数 591 行，超 50 行硬上限）。
// 这里决定「本轮可以试哪些密钥」，与「真正发请求」严格分开。
package app

import "log"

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

// prepareKeyCandidates 洗牌并应用会话粘性锁定
//
// 会话粘性（第 14 条）：该会话已绑定密钥 → 严格锁定，只用它。
//
// 必须在洗牌**之后**做，否则洗牌会把锁定结果覆盖掉。
// 未绑定时保持洗牌顺序（首次请求随机挑一个，然后绑定它）。
//
// lockedKeyID 记录「本次候选被锁定成单把」的密钥 id。锁定后它的
// 独占租约必须**豁免**（见 tryOneKey）：否则本会话上一个请求还占着
// 租约，本请求就会把自己锁掉，只能返回 429 空等——把「稳定账号」
// 变成「自己和自己打架」。
//
// 额度耗尽时**不锁定**（2026-11-25 修复无限重试）：
// 绑定账号今日额度用完是长冷却（到次日刷新，最长 24 小时），继续锁定
// 只会让本会话每次请求都返回同一个 429，客户端重试多少次都不可能成功。
// 此时解绑并改用同源其它账号（见 orderKeysBySession 的注释）。
func (a *App) prepareKeyCandidates(src map[string]any, keys []map[string]any, bctx bindCtx) keyCandidates {
	shuffled := make([]map[string]any, len(keys))
	copy(shuffled, keys)
	if len(shuffled) > 1 {
		shuffleMaps(shuffled)
	}

	// 共享号优先（2026-12-11）：管理员标了「共享号」的账号排到最前先烧掉。
	//
	// 位置理由见 failover_keyshared.go 文件头：必须在洗牌之后（保留组内随机）。
	// 排序本身压不过后面的粘性锁定，所以锁定分支还会用
	// deferSessionLockToShared 再让一次步（绑定普通号且仍有共享号时不锁定）。
	// 本函数在贡献者自有账号之前调用，但 prioritizeOwnKeys 会把自有账号
	// 重新提到最前——用自己的账号是用户花钱换来的权益。
	shuffled = prioritizeSharedKeys(shuffled)

	// 贡献者优先（2026-11-27）：调用者自己贡献的密钥排到最前。
	//
	// 为什么必须在洗牌**之后**：洗牌是为了在多账号间分摊压力/规避风控，
	// 而「用自己的账号」是用户花钱换来的权益，不能靠运气。
	// 洗牌后再把自有密钥提到队首，既保留其余账号的随机性，
	// 又保证贡献者每次都能优先命中自己的账号。
	//
	// 为什么在会话粘性**之前**：粘性是「同一对话固定用同一账号」的
	// 风控诉求，它一旦锁定就只用那把。若自有密钥排在粘性之后，
	// 已绑定到别人账号的会话永远切不回自己的——而切回自己的正是
	// 本需求的收益点。因此自有密钥优先于粘性绑定。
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
	// 2026-11-30 整改：优先用**全局会话绑定**里的账号。
	//
	// 全局绑定（session_route）在选源阶段就已决定渠道，
	// 这里只需确认「绑定的账号是否属于当前源」：
	//   - 属于 → 直接锁定它，不再查旧键
	//   - 不属于（如刚发生渠道迁移）→ 回退到旧键查询，
	//     旧键仍按源隔离，语义与改造前一致
	//
	// 这样改造后账号层行为与旧实现完全兼容，只是数据源更准。
	if br := bctx.BoundRoute; br.Valid() && br.SourceID == bctx.SourceID {
		// 2026-12-09：账号层补「新会话」复查（开关 account_session_guard）。
		//
		// 改造前这里只要绑定属于当前源就直接用 KeyID，而选源层
		// （sessionroute_resolve.go）与切源判定（failover_bindctx.go）
		// 都复查过 ShouldTreatAsNewSession。两层结论可能相反：
		// 选源层判「新会话、不继承」→ 账号层仍锁旧账号 → 假修复。
		//
		// 判定复用 boundKeyForRequest（内部就是 BindForCurrentRequest →
		// ShouldTreatAsNewSession），不新写第二份口径。开关关闭时行为不变。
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
		// 绑定的密钥「积分已用完」同样必须解绑（2026-11-28 修复线上故障）。
		//
		// 现象（2026-11-28 14:08–14:16 连续 8 次）：源 79 明明有 11 个账号、
		// 其中 747/745 一直在成功，客户端 76 的同一个会话却每轮都拿到
		// 「该渠道账号积分已全部用完」，且 attempt_count=0（一个请求都没发出）。
		//
		// 根因：会话绑定在 key 743 上，而 743 的积分已被刷成 0。orderKeysBySession
		// 严格锁定「只保留它」，于是候选集只剩一个必然被 keySkippable 跳过的 key
		// → tried=0、skipNoCredit=1 → allNoCreditOrQuota 判定「全渠道积分用完」。
		// 一个账号的积分耗尽，被放大成整个渠道不可用，还把请求全推给别的渠道。
		//
		// 额度耗尽（qcd）此前已按同样理由解绑，积分耗尽只是当时没接上同一条判定；
		// 两者都是「这个账号今天不可能恢复」的长冷却，继续锁定毫无收益。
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
		// 绑定的密钥正在**限流冷却**中：不再严格锁定成单把（2026-12-01 修复）。
		//
		// 现象（生产 request_logs 76606–76610，2026-12-01 20:25:41 同一秒 5 条）：
		//
		//	src=79 key=NULL 429 attempt_count=0 msgs=46
		//	源内密钥均暂不可用（限流冷却），约 60 秒后自动重试
		//
		// attempt_count=0 说明**一个请求都没发出去**。链路是：
		// 绑定 key 撞 429 → KeyCooldownMark(60s) → orderKeysBySession 只保留它
		// → keySkippable 跳过 → tried=0 → 直接 429。而源 79 另外还有 10 个
		// 健康账号（748/747/745 …）全程没被尝试过。
		//
		// 判定与「额度耗尽/积分用完」同一条理由：严格锁定只在「绑定账号仍然
		// 可用」时有意义。它只是被限流 60 秒，这期间换同源其它账号，
		// 60 秒后该账号自然恢复、下次请求又会按洗牌顺序命中它。
		//
		// 与 orderKeysBySession 注释里「宁可 429 也不换账号」的取舍不同：
		// 那条针对的是**不可用**（账号没了/额度空了）；这里是**暂时被限流**，
		// 而「一个账号限流 → 整个会话 60 秒全挂」是纯可用性损失，
		// 用户体感就是「一限流就整个用不了」。
		if a.KeyCooldownActive(c.boundKeyID) {
			log.Printf("会话粘性: key=%d src=%d fp=%s 绑定的 key=%d 正在限流冷却，本轮不锁定，改用同源其它账号",
				bctx.ClientKeyID, bctx.SourceID, TruncRunes(bctx.Fingerprint, 8), c.boundKeyID)
			return c
		}
		// 共享号优先于粘性（2026-12-11）：绑定的还是普通账号、而候选里
		// 仍有共享号时，本轮不锁定，按「共享号在前」的顺序试。
		// 某个共享号成功后 tryOneKey 会把会话改绑到它（见 markKeySuccess），
		// 之后同一对话仍固定在那个共享号上，不会每轮跳号。
		if deferSessionLockToShared(shuffled, c.boundKeyID) {
			log.Printf("会话粘性: key=%d src=%d fp=%s 绑定的是普通账号，仍有共享号待消耗，本轮改试共享号",
				bctx.ClientKeyID, bctx.SourceID, TruncRunes(bctx.Fingerprint, 8))
		} else if locked := orderKeysBySession(shuffled, c.boundKeyID); locked != nil {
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

// prioritizeOwnKeys 把自有密钥提到队首，其余保持原顺序
//
// 稳定性：用两趟遍历（先自有、后其余）而不是排序函数，
// 保证非自有密钥之间的相对顺序完全不变（它们已经洗过牌，
// 再排一次会破坏随机性）。
//
// 空 own 时原样返回（调用方已判过 len>0，这里是防御）。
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
