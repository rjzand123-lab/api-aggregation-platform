// 单个密钥的尝试流程：抢独占租约 → 发请求 → 400 降级重试 → 结果分类。
// 豁免：210 行（200 目标线之上，240 死线之下）。原因：tryOneKey / classifyFailure / finalOutcome / onKeySuccess / shortCircuitOn400 是单把密钥一次尝试的完整生命周期（抢租约→发请求→分类→冷却/绑定），分类顺序本身有语义，拆开会让「顺序不能改」失去可读位置。
// 已确认：无重复代码（check-duplicates.sh 已跑，本文件无真重复函数）、职责单一、无法按子流程继续拆。
//
// 从 failover_part4.go 的 trySourceKeys 抽出（原函数 591 行，超 50 行硬上限）。
// 这段是数据面最热的路径，每个请求都会走，改动必须逐条对照注释里的实测依据。
package app

import (
	"context"

	"aiapigo/internal/risk"
)

// keyAttemptOutcome 单密钥尝试的结果分类
type keyAttemptOutcome int

const (
	outcomeOK           keyAttemptOutcome = iota // 成功
	outcomeClientFault                           // 400 客户端参数错误 → 立即短路，不再换密钥/源
	outcomeQuota                                 // 额度耗尽 → 长冷却
	outcomeRateLimited                           // 限流
	outcomeStreamOK                              // 流式已输出内容 → 短路
	outcomeFailed                                // 其它失败 → 继续试下一把
	outcomeSourceReject                          // 上游按内容/渠道策略拒绝本请求 → 停本源，换源
)

// tryOneKey 尝试单个密钥，返回结果与分类
//
// 调用方（trySourceKeys）负责根据分类决定「继续 / 短路返回 / 标记冷却」。
func (a *App) tryOneKey(ctx context.Context, src, sk map[string]any, body map[string]any, stream bool,
	clientModel string, bctx bindCtx, lockedKeyID int) (*AttemptResult, keyAttemptOutcome) {

	keyID := intOf(sk, "id")

	// 最终发送前闸门：这里看到的是已经按本源能力重建、即将序列化的 body。
	// 传入这一把实际密钥：源/档位/账号白名单都按「真要发的账号」判定，
	// 而不是入口时选中的初始源。必须在租约、解密与 HTTP 之前返回，
	// 且不能进入任何密钥冷却分支。
	if verdict := a.RiskAssess(ctx, src, sk, body, nil, "upstream_attempt"); verdict != nil &&
		verdict.Action == risk.ActionBlock {
		return &AttemptResult{
			OK: false, HTTP: 451, RiskBlocked: true, RiskVerdict: verdict, RiskBody: body,
			UpstreamCodeNorm: "content_blocked",
			ClientMessage:    ModerationBlockMessageFor(RiskScopeFromContext(ctx).AutoBan),
			Error:            "本地内容安全判定拦截，未发送上游",
		}, outcomeClientFault
	}

	// 密钥独占（第 14 条）：该密钥正被另一个请求使用 → 本轮越过它。
	//
	// 「正在被使用」用 Redis 租约表达（SetNX 抢，TTL 兜底，持有期间续期）。
	// 目的：避免并发请求同时打在同一个账号上，把该账号的每日额度迅速打满
	// （WorkBuddy 这类一天有限额的渠道尤其明显）。
	//
	// 注意顺序：必须在「积分/额度检查」之后、真正发请求之前抢租约，
	// 因为发请求前才知道这个密钥是不是真的可用。
	if busy, release := a.acquireKeyLease(keyID, bctx.Exclusive, lockedKeyID); busy != nil {
		return busy, outcomeFailed
	} else if release != nil {
		defer release()
	}

	keyPlain := a.KeyDecrypt(strOf(sk, "key_value"))
	if keyPlain == "" {
		return nil, outcomeFailed
	}

	at := a.sendAndRepair(ctx, src, sk, keyPlain, body, stream, clientModel)
	if at != nil && at.RiskBlocked {
		// 本地拦截不是上游失败：不做 400 修复、限流/额度分类或密钥冷却。
		return at, outcomeClientFault
	}

	// 成功判定必须排除「2xx 但零内容」：NoContent 由 attempt 层
	// （no_content.go）或流式收尾置位，它不是成功——放它过就会短路掉
	// 换密钥/换源，客户端拿到空回复而日志显示一切正常（审查 06 🟡3）。
	// 落到下面的 classifyFailure → finalOutcome 后，isUpstreamNonClientError(200)
	// 不成立、也不命中限流/额度，因此不会冤枉地冷却这把密钥。
	if at.OK && !at.NoContent {
		a.onKeySuccess(keyID, bctx)
		return at, outcomeOK
	}

	// 上游 400：参数错立即短路；内容/渠道策略拒绝交给换源（判据见 rejectpolicy.go）
	if at.HTTP == 400 {
		return a.handle400(src, sk, at, clientModel, stream)
	}

	// 失败后果分类：额度耗尽 / 限流分流 / 其它上游失败的冷却标记
	return a.classifyFailure(src, sk, at, stream)
}

// classifyFailure 失败后果分类：额度耗尽 / 限流分流 / 其它上游失败的冷却标记
//
// 顺序有讲究（与 PHP 及历史实测一致），改动前务必逐条核对：
//  1. 额度耗尽（402 或响应体命中关键词）→ 长冷却，等到每日刷新
//  2. 限流码 → 按分钟级/日级分流
//  3. 其它非客户端错误 → 短冷却，继续换下一把
//  4. 流式已输出 → 短路（避免客户端收到两段回复）
func (a *App) classifyFailure(src, sk map[string]any, at *AttemptResult, stream bool) (*AttemptResult, keyAttemptOutcome) {
	keyID := intOf(sk, "id")
	// 额度耗尽（402 或响应体命中关键词）：不是限流，等到每日刷新时刻才恢复。
	// 必须在「限流码」判断**之前**并且互斥：402 命中额度就不该再按 60 秒冷却。
	if QuotaExhausted(src, at.HTTP, at.Body) {
		// 反代账号被判额度耗尽前先实时查积分：还有余额说明是上游误报/限流文案，不锁账号（2026-12-19）。
		if a.RelayCreditsStillAvailable(src, sk) {
			kcs := a.KeyCooldownSec(src)
			a.KeyCooldownMark(keyID, &kcs)
		} else if sec := a.QuotaCooldownMark(src, keyID); sec > 0 {
			return at, outcomeQuota
		}
	}

	// 排队中（Qoder 10605 / RESOURCE_LIMIT）：上游明说「等 N 秒再来」。
	//
	// 必须排在 401/403 分支之前：这类响应的外层码是 403，走通用分支会被
	// 判成「凭据失效」并锁源 30 分钟——而真实原因只是套餐容量排队，
	// 30 秒后就能正常调用（request_logs 124499/124500 实测）。
	if sig := UpstreamQueueSignal(at.Body, []byte(at.Error)); sig.Queued {
		sec := QueueRetrySeconds(sig)
		at.RetryAfter = sec
		a.QueueCooldownMark(src, keyID, sec)
		return at, outcomeFailed
	}

	// 限流码：按「分钟级」还是「日级」分流处理（2026-11-23 修复封号风险）
	//
	// 为什么必须分流：
	//   · 分钟级限速（日日新这类「每分钟 N 次、每日额度很大」）——
	//     过了这一分钟自动恢复，保持 60 秒短冷却。锁长了等于白白浪费
	//     优质上游的容量，这是本项目主要使用的形态。
	//   · 日级/小时级限流（魔塔这类 24 小时）——若仍按 60 秒冷却，
	//     一天会重打 1440 次，上游风控视角就是「被限制后仍高频冲击」，
	//     实测后果是账号被封 7 天。
	//
	// 分流依据见 isLongRateLimit：优先信上游的 Retry-After，
	// 其次看响应体是否含「每天/24小时/明天再试」这类日级语义。
	if RateLimitCodes(src)[at.HTTP] {
		// 限流码里也可能藏着「额度已用尽」（2026-11-28 线上实证）：
		//
		//	HTTP 429 {"error":{"data":{"code":14018,
		//	  "msg":"额度已用尽，请访问以下链接，购买加量包以获取更多额度…"}}}
		//
		// 上游用 429 表达「今天没额度了」。若按普通限流只冷却 60 秒，
		// 60 秒后同一个已空的账号又会被选中、又打一次上游、又回同一个 429，
		// 全天反复空打（这正是「账号明明冷却了还在往上面请求」的第二个成因）。
		// 命中额度关键词时按「锁到刷新时刻」的长冷却处理。
		quotaWord := quotaBodyMatch(QuotaKeywords(src), at.Body)
		// 反代账号实时积分 > 0：上游说额度没了但账号还有钱，不锁一整天，按普通限流短冷却（2026-12-19）。
		creditsLeft := quotaWord && a.RelayCreditsStillAvailable(src, sk)
		if quotaWord && !creditsLeft {
			sec := a.LongRateLimitMark(src, keyID, at.RetryAfter)
			logQuotaOrRateLimit("额度耗尽(429)", keyID, intOf(src, "id"), sec, at.RetryAfter)
			return at, outcomeQuota
		}
		if !creditsLeft && isLongRateLimit(at.RetryAfter, at.Body) {
			sec := a.LongRateLimitMark(src, keyID, at.RetryAfter)
			logQuotaOrRateLimit("日级限流", keyID, intOf(src, "id"), sec, at.RetryAfter)
			return at, outcomeRateLimited
		}
		// 限流冷却时长按源可配（默认 60 秒，见 cooldown_sec.go）
		kcs := a.KeyCooldownSec(src)
		a.KeyCooldownMark(keyID, &kcs)
	}

	// 其它「非客户端参数错误」的上游失败（401/403/404/5xx/网络错误）：
	// **也一并让该密钥短暂冷却并继续试下一把密钥**。
	//
	// 2026-11-23 按需求统一：只要不是 400 这类「客户端自己请求错了」，
	// 都要自动尝试下一个密钥。此前 401/403 只是继续循环，但**不标记冷却**，
	// 于是同一个坏密钥在每一轮里都会被重新选中、重新撞一次上游
	// （一轮内有 N 把 key 就是 N 次无效请求，且下一轮还会重复）。
	//
	// 冷却时长取 60 秒而不是额度耗尽的长冷却：401/403 可能只是这一把 key
	// 被上游临时风控，长冷却会让管理员换了 key 也要等一整天才恢复。
	if isUpstreamNonClientError(at.HTTP) && !RateLimitCodes(src)[at.HTTP] {
		// 401/403/5xx 这类也按可配置时长冷却：默认仍是 60 秒，
		// 管理员若把该源配成一天，说明他清楚这些 key 短期救不回来。
		kcs := a.KeyCooldownSec(src)
		a.KeyCooldownMark(keyID, &kcs)
	}

	return at, finalOutcome(at, stream)
}

// finalOutcome 兜底分类：流式已输出 → 短路；否则继续试下一把
//
// 流式必须「仅 2xx 且已输出内容」才短路，否则客户端会收到两段回复。
func finalOutcome(at *AttemptResult, stream bool) keyAttemptOutcome {
	if stream && at.HTTP > 0 && at.HTTP < 400 && !at.NoContent {
		return outcomeStreamOK
	}
	return outcomeFailed
}

// onKeySuccess 密钥成功后的收尾：清冷却 + 更新会话绑定
func (a *App) onKeySuccess(keyID int, bctx bindCtx) {
	a.KeyCooldownClear(keyID)
	// 成功即解除额度耗尽冷却：说明「今天额度用完了」这个判断已经不成立
	// （上游可能重置了额度、或该账号换了计费方式）。
	a.QuotaCooldownClear(keyID)
	// 会话粘性：把「这次成功的密钥」记到该会话上。
	//
	// 为什么要在这里**重写**绑定而不是只在首次写：
	// 绑定的密钥可能后来被限流/停用，这次实际用的是别的密钥——
	// 若不更新，后续请求还会先试那个已失效的，白白多打一次上游。
	// 以「本次真正成功的密钥」为准，绑定始终指向当前可用且账号稳定的那把。
	if bctx.Affinity && bctx.Fingerprint != "" {
		// 2026-11-30 整改：改为写**全局会话绑定**（channel+account 组合）。
		//
		// 旧写法只写按源键 sess:{key}:{src}:{fp}，导致「换源=换键=读不到绑定」，
		// 于是渠道排序一变会话就迁移渠道。新写法把组合写进全局键，
		// 并带 generation 做 CAS，防旧请求覆盖新绑定。
		//
		// 旧键**同时**写入，仅用于回滚期兼容（新代码读新键优先）。
		// 待兼容层移除时一并删掉（见 sessionroute_legacy.go 移除条件）。
		a.CommitSessionRoute(bctx.ClientKeyID, bctx.Fingerprint, bctx.BoundRoute,
			bctx.SourceID, keyID, bctx.MsgCount, bctx.ClientModel)
		a.SessionBindSet(bctx.ClientKeyID, bctx.SourceID, bctx.Fingerprint, keyID, bctx.MsgCount)
	}
}

// shortCircuitOn400 上游 400 参数错误的短路处理
//
// **立即短路，不再换密钥、不再换备源、不冷却源。**
//
// 依据：400 是「你这次请求的参数不对」，与密钥、源的健康度都无关。
// 换 3 把密钥、再换 3 个备源，上游对这同一份 body 只会回同一个 400，
// 白白放大 6 倍上游请求量，还让客户端多等几秒才拿到同一个错误。
//
// 更糟的连带伤害（2026-11-23 排查实证）：这些 400 会被计入源失败，
// 而 failover 换源后落库的 source_id 又是初始源 —— 结果「moss 报 400」
// 被记成「超算中心失败 14 次」，超算因此被冷却，moss 的 fail_count 仍是 0。
// 真正坏的源没被标记，无辜的源被砍掉。
//
// 例外：上面的 sanitizeChatMessages 清洗重试已经试过一次，仍未通过
// 才走到这里，说明不是能被自动修复的脏数据，交给客户端自己修。
// 注意用 at.HTTP == 400 而非 4xx：401/403 是凭据问题，
// 必须继续换密钥（另一把 key 可能有效），429 也必须继续换。
func (a *App) shortCircuitOn400(src, sk map[string]any, at *AttemptResult, clientModel string, stream bool) *AttemptResult {
	at.LastSource = src
	at.LastKey = sk
	// 400 直接返回客户端，所以这里必须给出脱敏文案
	// （否则上层只能回落到「上游请求失败，请稍后重试」，
	//  用户就不知道是自己的参数要改）。
	at.ClientMessage = a.publicFailMessage(at, clientModel, stream)
	return at
}
