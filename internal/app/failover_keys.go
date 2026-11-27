// 源内密钥的候选准备：洗牌、会话粘性锁定、跳过判定。
//
// 从 failover_part4.go 的 trySourceKeys 抽出（原函数 591 行，超 50 行硬上限）。
// 这里决定「本轮可以试哪些密钥」，与「真正发请求」严格分开。
package app

import "log"

// keySkipState 本轮跳过的统计（用于失败文案与 Retry-After 计算）
type keySkipState struct {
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
func (a *App) prepareKeyCandidates(keys []map[string]any, bctx bindCtx) keyCandidates {
	shuffled := make([]map[string]any, len(keys))
	copy(shuffled, keys)
	if len(shuffled) > 1 {
		shuffleMaps(shuffled)
	}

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
	if !bctx.Affinity || bctx.Fingerprint == "" {
		return c
	}
	c.boundKeyID = a.SessionBindGet(bctx.ClientKeyID, bctx.SourceID, bctx.Fingerprint, bctx.MsgCount)
	if c.boundKeyID > 0 {
		// 绑定的密钥今日额度已耗尽：长冷却，当天不可能恢复 → 不锁定，
		// 换用同源其它账号。否则本会话会一直拿到「今日额度已用完」。
		if a.QuotaCooldownActive(c.boundKeyID) {
			log.Printf("会话粘性: key=%d src=%d fp=%s 绑定的 key=%d 今日额度已耗尽，解绑改选其它账号",
				bctx.ClientKeyID, bctx.SourceID, truncateRunes(bctx.Fingerprint, 8), c.boundKeyID)
			c.boundKeyID = 0
			return c
		}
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
	log.Printf("会话粘性: key=%d src=%d fp=%s msgs=%d bound=%d 命中=%s 锁定=%s 首选=%d 候选=%d",
		bctx.ClientKeyID, bctx.SourceID, truncateRunes(bctx.Fingerprint, 8),
		bctx.MsgCount, c.boundKeyID, hit, lockTxt, firstKeyID(c.shuffled), len(c.shuffled))
	return c
}

// keySkippable 判定该密钥本轮是否应跳过
// （连续失败降级 / 限流冷却 / 额度耗尽 / 积分用完）
//
// 返回 (是否跳过, 用于失败文案的占位结果)；调用方负责累加 keySkipState。
//
// src 用于反代账号的积分判定：要读 quota_reset_hour 才能算出恢复时刻。
// 非反代源传 nil 即可（那些源没有账号积分概念，下面会跳过该项）。
func (a *App) keySkippable(src, sk map[string]any) (*AttemptResult, string) {
	keyID := intOf(sk, "id")

	// 连续失败超限：自动降级跳过
	if intOf(sk, "consecutive_fail") >= SourceKeyMaxFail {
		return &AttemptResult{
			Error: "key id=" + itoa(keyID) + "（" + strOf(sk, "note") + "）连续失败 " +
				itoa(intOf(sk, "consecutive_fail")) + " 次已降级",
		}, "degraded"
	}
	// 已撞过限流：跳过。时长按源可配（默认 60 秒）。
	if a.KeyCooldownActive(keyID) {
		return &AttemptResult{
			HTTP: 429, Error: "密钥正在限流冷却",
			RetryAfter: a.KeyCooldownSec(src),
		}, "cooling"
	}
	// 今日额度已耗尽：直接越过。
	// Retry-After 恒给 60 秒（让客户端稍后重试其它账号），
	// 真正的跳过时长由 Redis 的 qcd: 键决定（默认 24 小时，见 QuotaCooldownSec）。
	if a.QuotaCooldownActive(keyID) {
		return &AttemptResult{
			HTTP: 429, Error: "该账号今日额度已用完，等待刷新",
			RetryAfter: 60,
		}, "quota"
	}
	// 反代账号积分用完：直接越过该账号。
	//
	// 这条判定此前**从未生效**——skipNoCredit 字段与 allNoCreditOrQuota 的
	// 文案都写好了，但没有任何地方给它赋值，转发链路也根本不读积分。
	// 结果是「余额 0 的账号照常被选中、每次都打上游拿 402」，既浪费
	// 一次往返、又让上游看到无谓的失败请求。
	if src != nil {
		if st, ok := a.relayStateOf(src, sk); ok {
			if sec := a.RelayCreditRecover(src, st, a.Now()); sec > 0 {
				// 文案带出真实等待时长，方便管理员判断是签到未到还是额度未刷新
				return &AttemptResult{
					HTTP: 429, Error: "该账号积分已用完，" + cooldownWaitText(sec) + "后恢复",
					RetryAfter: 60,
				}, "ncredit"
			}
		}
	}
	return nil, ""
}

// acquireKeyLease 抢密钥独占租约
//
// 返回 (busy, release)：busy 非空表示该密钥正被其它请求占用；
// release 非空时调用方必须 defer 它（释放租约并停止续期）。
//
// 「正在被使用」用 Redis 租约表达（SetNX 抢，TTL 兜底，持有期间续期）。
// 目的：避免并发请求同时打在同一个账号上，把该账号的每日额度迅速打满
// （WorkBuddy 这类一天有限额的渠道尤其明显）。
//
// 锁定密钥豁免独占（2026-11-24）：
//
// 独占的本意是「避免并发请求把同一账号额度打满」。但会话被
// 严格锁定后，同一会话的连续请求**必须**用同一把密钥——若还
// 按独占拒绝，就会变成「自己上一个请求的租约挡住自己」，只能
// 空等 429，而换账号又是绝对不允许的。两害相权，这里放行。
//
// 代价可接受：被豁免的只是「同一会话的串行请求」，同一会话
// 本身就是串行发起的，不会真的并发打爆额度；其它会话的请求
// 仍受独占保护，不会来抢这把。
func (a *App) acquireKeyLease(keyID int, exclusive bool, lockedKeyID int) (*AttemptResult, func()) {
	if !exclusive {
		return nil, nil
	}
	exempt := lockedKeyID > 0 && keyID == lockedKeyID
	if exempt {
		return nil, nil
	}
	if !a.KeyLeaseAcquire(keyID) {
		return &AttemptResult{
			HTTP: 429, Error: "该账号正在处理其它请求（密钥独占中）",
			RetryAfter: 2,
		}, nil
	}
	stop := make(chan struct{})
	// 长回答/流式可能持续数分钟，租约要一直续着，否则中途被别的请求挤进来
	go a.KeyLeaseRenewLoop(keyID, stop)
	return nil, func() {
		close(stop)
		a.KeyLeaseRelease(keyID)
	}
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
