// 故障切换与重试：源内密钥随机化、同源换模型、多备源遍历、429 挂起重试、源级冷却回写。
//
// 严格对齐 PHP common/proxy-retry.php + common/proxy-failover.php。
// 这是数据面最核心的一段，每条策略都有明确的线上依据：
//   - 密钥随机起始：避免总是先打第一个 Key 导致它先被限流
//   - 有备源可切时完全不等待：否则白等十几秒，用户体感就是没反应
//   - 上限 55s < 外层 60s：超过仍 429 就快速失败，让客户端拿 Retry-After 自行退避
//   - 连续 2 个 key 无 HTTP 响应就跳出本源：避免 5 个 key × 60s 干等
//   - 流式只在「已输出内容」时短路：避免客户端收到两段回复
package app

import (
	"context"
	"io"
	"log"
	"strings"
	"time"
)

// 重试常量（与 PHP 完全一致）
const (
	// 单 Key 连续失败上限：超过自动跳过
	SourceKeyMaxFail = 3

	// 429 首轮快速重试间隔（秒）
	SourceKeyRetryFirstWait = 2
	// 429 持续时的探测间隔（秒）
	SourceKeyRetryProbeWait = 4
	// 429 挂起总预算（秒），必须小于外层 V1WaitMaxTotal
	SourceKeyRetryMax = 55

	// 多备源遍历上限默认值（settings.failover_max_sources 可覆盖）
	defaultFailoverMaxSources = 3
)

// bindCtx 会话绑定与密钥独占的上下文
//
// 单独打包成一个结构体而不是往每个函数再加两三个参数：
// trySource → tryBackups → trySource → trySourceKeys 是四层调用链，
// 逐个加参数会让签名迅速膨胀，且新增一项配置就要改四处。
//
// 零值 = 两个功能都关闭（行为与改造前完全一致），因此旧调用方无需感知。
type bindCtx struct {
	// ClientKeyID 客户端密钥 id（会话绑定的隔离维度）
	ClientKeyID int
	// SourceID 当前源 id（会话绑定的隔离维度）
	//
	// 必须按源隔离：密钥 id 是 source_keys 的全局主键，不同源不通用。
	// 不含源 id 时，failover 切到备源成功后会把绑定写成备源的密钥 id，
	// 回到原源就读到一把不在自己候选里的 id → 账号漂移（实测复现）。
	SourceID int
	// Fingerprint 会话指纹（空 = 无法识别会话，不做绑定）
	Fingerprint string
	// MsgCount 本次请求的 messages 条数（识别「换了新对话」用）
	//
	// 同一段对话消息数只增不减，新对话一定从少量消息开始；据此判断
	// 指纹相同但其实是新对话的情形（详见 sessionbind.go 的 sessionBindState）。
	MsgCount int
	// Affinity 是否启用会话粘性
	Affinity bool
	// Exclusive 是否启用密钥独占
	Exclusive bool
}

// AttemptResult 一次上游尝试的结果
type AttemptResult struct {
	OK         bool
	HTTP       int
	Body       []byte
	Error      string
	RetryAfter int
	NoContent  bool
	// 流式响应体（OK 且 stream 时非 nil）
	StreamBody io.ReadCloser
	Duration   time.Duration
	// Streamed 是否已向客户端输出过内容（流式短路判定用）
	Streamed bool

	// LastKey 最后尝试的那个密钥行（失败时也要落日志：否则
	// request_logs 的 source_key_note 恒为空，排查时不知道是哪把 key 挂的）。
	// 只在失败路径使用，成功路径由 FailoverResult.SourceKey 承载。
	LastKey map[string]any

	// LastSource 最后真正失败的那个源。
	//
	// 为什么必须单独记（2026-11-23 修复）：failover 会先试初始源、再依次试备源，
	// 而落日志时用的是 FailoverResult.Source（初始选源）。于是「初始源 A、实际
	// 失败在备源 B」的场景里，request_logs.source_id 记成 A、错误消息里却写着 B：
	//
	//	source_id = 74（超算中心）  错误消息 = 源「moss」#77 ...
	//
	// 后果是 A 被反复记失败并进入冷却，B 的 fail_count 始终为 0——真正坏的源
	// 没被标记，无辜的源被砍掉，可用容量凭空减少。排查时也完全对不上号。
	LastSource map[string]any

	// Payload 实际发往上游的请求体（仅失败时保留，供 payload_log 落盘排查）。
	//
	// 为什么需要：上游 400 只说一句 invalid_request，不告诉你是哪个字段；
	// 而没有原始请求体就无法逐字段比对「我们能发什么 / 上游不认什么」。
	// 之前日志里 Body 恒为 nil（见 chat.go 的 Body: nil），导致这类问题只能靠猜。
	// 只在失败时赋值：成功请求体通常是几十上百 KB，没必要常驻内存。
	Payload []byte

	// ClientMessage 可以安全返回给 API 调用方的错误消息（脱敏后）。
	//
	// 为什么要把「内部诊断」和「对外文案」分开：
	// FailoverResult 的 Error 是给管理员排查用的，里面刻意写了源名、源 id、
	// 密钥 id 与备注、以及**实际发给上游的真实模型名**（如 nex-n2.6-2026-11-05）。
	// 这些一旦原样返回给终端用户，等于把后端的渠道结构、真实模型、密钥编号
	// 全部泄出去——而用户那边看到的本该是自己请求的别名（如 deepseek-flash）。
	//
	// 所以：Error 只落日志；客户端拿 ClientMessage。为空时由上层回落为
	// 一条通用文案（宁可少说，不可多说）。
	ClientMessage string

	// 三段耗时绝对时间点（落 request_logs 的 recv_at/sent_at/resp_at）。
	// 只有 Duration 总耗时无法区分瓶颈在网络、上游还是自身处理。
	SentAt time.Time
	RespAt time.Time

	// QuotaExhausted 本次失败是否因「上游每日额度耗尽」
	//
	// 单独标记的原因：额度耗尽也用 429 对外（客户端该退避），但**绝不能**
	// 触发源级限流冷却——密钥级已按刷新时刻冷却，源级再锁 60 秒会让
	// 同源其它还有额度的账号被连带跳过（多账号渠道直接少容量）。
	QuotaExhausted bool
}

// FailoverResult 故障切换最终结果
type FailoverResult struct {
	Client      *Client
	Result      *AttemptResult
	Source      map[string]any
	SourceKey   map[string]any
	Switched    bool
	Model       string
	KeyCooldown bool
	NoCredit    bool

	// 请求三段耗时（毫秒级，落 request_logs 的 recv_at/sent_at/resp_at）。
	// 用于区分「网络慢 / 上游慢 / 我们自己处理慢」——没有这三个点，
	// 日志里只有一个 response_ms 总耗时，出问题无法定位瓶颈在哪一段。
	RecvAt time.Time // 收到客户端请求
	SentAt time.Time // 发出上游请求
	RespAt time.Time // 上游响应返回
}

// FailoverMaxSources 备源遍历上限（夹紧 1-8）
func (a *App) FailoverMaxSources() int {
	n := a.SettingInt("failover_max_sources", defaultFailoverMaxSources)
	if n < 1 {
		return 1
	}
	if n > 8 {
		return 8
	}
	return n
}

// RateLimitCodes 该源的限流状态码集合（默认仅 429）
func RateLimitCodes(src map[string]any) map[int]bool {
	raw := strOf(src, "rate_limit_codes")
	if strings.TrimSpace(raw) == "" {
		return map[int]bool{429: true}
	}
	out := map[int]bool{}
	for _, part := range strings.Split(raw, ",") {
		if n, ok := toIntStrict(strings.TrimSpace(part)); ok && n > 0 {
			out[n] = true
		}
	}
	if len(out) == 0 {
		return map[int]bool{429: true}
	}
	return out
}

// ProxyWithFailover 带故障切换的转发
//
// allowModelSwitch 仅 auto 模式为 true：显式指定模型时绝不偷换模型。
func (a *App) ProxyWithFailover(
	ctx context.Context,
	src map[string]any,
	body map[string]any,
	stream bool,
	clientModel string,
	client *Client,
	tierHint *int,
	allowModelSwitch bool,
	session map[string]string,
) *FailoverResult {
	recvAt := time.Now()
	keys := a.SourceKeysEnabled(intOf(src, "id"))

	// 会话粘性 / 密钥独占（第 14 条）：按源的三态开关决定是否启用。
	//
	// 注意这里**不能用 len(session) > 0 作为前置条件**（曾经的写法，已修）：
	// 绝大多数客户端根本不发 X-Session-Id 之类的头，session 恒为空 map。
	// 若以「有头」为前提，会话粘性对这些客户端**完全失效**——而内容指纹
	// （system + 首条 user 的哈希）恰恰就是为「客户端不配合」的场景准备的兜底。
	// 现在只要开了粘性就尝试算指纹，算不出来（如空 messages）才自然退化。
	affinity := a.SessionAffinityEnabled(src)
	exclusive := a.KeyExclusiveEnabled(src)
	bctx := bindCtx{}
	if affinity || exclusive {
		fp := ""
		if affinity {
			fp = SessionFingerprint(session, body)
		}
		bctx = bindCtx{
			ClientKeyID: client.KeyID,
			SourceID:    intOf(src, "id"),
			Fingerprint: fp,
			MsgCount:    countMsgList(body["messages"]),
			Affinity:    affinity,
			Exclusive:   exclusive,
		}
	}

	// 先看还有没有别的源能接：有 → 本源内最多等 0 秒就切备源
	altCount := 0
	if cands := a.SourceCandidates(clientModel, []int{intOf(src, "id")}, SelectCtx{
		KeyType: client.KeyType, UserID: client.UserID, TierMask: &client.EffectiveTierMask, RelayAllowed: client.RelayAllowed, ExtraTierMask: client.ExtraOnlyTierMask(),
	}); len(cands) > 0 {
		altCount = len(cands)
	}
	retryMax := SourceKeyRetryMax
	if altCount > 0 {
		retryMax = 0 // 有备源可切时完全不等待
	}
	retryDeadline := time.Time{}
	// 流式与非流式**一致**挂起（2026-11-23 按需求改）：
	//
	// 旧实现只有流式才设 retryDeadline，非流式 retryMax 恒为 0 —— 于是同一个
	// 上游、同样的 429，流式客户端会等到密钥恢复，非流式客户端立刻拿到 429。
	// 用户体感是「同一个模型，有的客户端能用有的不能用」，且非流式调用方
	// 往往不实现退避重试，直接失败。
	//
	// 现在两者共用同一条预算：SourceKeyRetryMax（55s）< 外层 60s。
	// 有备源可切时仍是 0 秒（快速切源，不白等），逻辑与流式完全一致。
	if retryMax > 0 {
		retryDeadline = time.Now().Add(time.Duration(retryMax) * time.Second)
	}

	var lastFail *AttemptResult

	// 会话是否已锁定某把密钥（严格粘性生效的前提）。
	//
	// 在主源尝试**之前**先读一次，用途是决定「主源失败后要不要切备源」：
	// 已锁定 = 该会话已有稳定账号，切备源会换账号（风控特征）→ 不切。
	// 未锁定 = 首次请求，还没有账号可漂移 → 正常切源是纯收益。
	//
	// 这里多读一次 Redis 是有意的：trySource 内部还会再读一次（它要拿到
	// 具体的 boundKeyID 去锁定候选）。这次读只为一个布尔判断，开销是
	// 一次 GET，相比「切错账号被上游风控」的代价可以忽略。
	sessionLocked := false
	if bctx.Affinity && bctx.Fingerprint != "" {
		sessionLocked = a.SessionBindGet(
			bctx.ClientKeyID, bctx.SourceID, bctx.Fingerprint, bctx.MsgCount) > 0
	}

	// ① 优先源
	if r := a.trySource(ctx, src, body, stream, clientModel, keys, allowModelSwitch, retryDeadline, bctx, &lastFail); r != nil {
		a.SourceCooldownClear(intOf(src, "id"))
		r.Client = client
		r.RecvAt = recvAt
		return r
	}

	// ② 多备源遍历
	//
	// 严格锁定下**禁止跨源漂移**（2026-11-24）：
	//
	//	会话粘性锁定的是「主源上的某把密钥」。若主源失败就切备源，备源会
	//	用自己的 SourceID 重算绑定键（见 tryBackups 注释），那里必然没有
	//	绑定 → 重新随机挑一把 → 从上游看就是「同一段对话换了账号」，正是
	//	要消除的风控特征。所以锁定生效时宁可直接失败，也不切源换人。
	//
	//	只有「本会话尚未绑定」（首次请求）时才允许正常切备源——此时还没
	//	有账号可漂移，切源是纯收益。
	if !sessionLocked {
		if r := a.tryBackups(ctx, src, body, stream, clientModel, client, tierHint, bctx, &lastFail); r != nil {
			r.Client = client
			r.RecvAt = recvAt
			return r
		}
	} else {
		log.Printf("会话锁定: key=%d src=%d fp=%s 主源失败且已锁定账号，跳过备源（不换账号）",
			bctx.ClientKeyID, bctx.SourceID, truncateRunes(bctx.Fingerprint, 8))
	}

	// 全部失败
	final := lastFail
	if final == nil {
		final = &AttemptResult{Error: "上游请求失败（无可用密钥）"}
	}
	// 失败也要带上是哪把 key、哪个源挂的：之前恒为 nil，日志里
	// source_key_id / source_key_note 全空，无法定位故障密钥。
	//
	// Source 用「最后真正失败的那个源」而不是初始 src：failover 可能已切到备源，
	// 用初始 src 会把失败记到无辜的源头上（并让它被冷却），真正坏的源却 fail_count=0。
	// 注意 Model 仍用 clientModel —— 那是客户端请求的名字，与源无关。
	finalSource := src
	if final.LastSource != nil {
		finalSource = final.LastSource
	}
	return &FailoverResult{
		RecvAt:    recvAt,
		Client:    client,
		Result:    final,
		Source:    finalSource,
		SourceKey: final.LastKey,
		Model:     clientModel,
	}
}

// trySource 尝试一个源直到彻底失败
func (a *App) trySource(
	ctx context.Context,
	src map[string]any,
	body map[string]any,
	stream bool,
	clientModel string,
	keys []map[string]any,
	allowModelSwitch bool,
	retryDeadline time.Time,
	bctx bindCtx,
	lastFail **AttemptResult,
) *FailoverResult {
	*lastFail = nil // 失败结果只反映本源，避免沿用上一个源的错误去标记冷却

	r := a.trySourceKeys(ctx, src, keys, body, stream, clientModel, bctx, lastFail, retryDeadline)
	if r != nil {
		return r
	}

	// 同源换模型：仅 auto 模式
	if allowModelSwitch {
		for _, alt := range sourceOtherModels(src, clientModel) {
			altBody := copyMap(body)
			altBody["model"] = SourceMapModel(src, alt)
			r := a.trySourceKeys(ctx, src, keys, altBody, stream, clientModel, bctx, lastFail, retryDeadline)
			if r != nil {
				r.Switched = true
				r.Model = alt
				return r
			}
		}
	}

	// 密钥级冷却/积分用完导致本轮没真正打上游：不延长源级冷却
	if *lastFail != nil && ((*lastFail).NoContent || (*lastFail).RetryAfter > 0 && (*lastFail).HTTP == 429) {
		// 仅作说明：下面按具体错误决定是否冷却
	}
	if fail := *lastFail; fail != nil && fail.HTTP == 429 && fail.RetryAfter > 0 {
		// 本轮的 429 已在上面被 key 级冷却吸收，这里不额外冷却源
	}

	// 源彻底失败：限流/401/403/5xx 才冷却；400 参数错、http=0 网络错不冷却
	a.cooldownOnFailure(src, *lastFail)
	return nil
}

// tryBackups 多备源遍历
func (a *App) tryBackups(
	ctx context.Context,
	src map[string]any,
	body map[string]any,
	stream bool,
	clientModel string,
	client *Client,
	tierHint *int,
	bctx bindCtx,
	lastFail **AttemptResult,
) *FailoverResult {
	tried := []int{intOf(src, "id")}
	max := a.FailoverMaxSources()

	for len(tried) <= max {
		// 必须把 tierHint 传下去：主源是按「显式档位前缀」选的（如「高级/deepseek-flash」），
		// 切备源时若丢掉档位约束，SourceCandidates 会在**所有**该密钥可达的档位里重排，
		// 于是「请求高级档 → 主源挂了 → 备源落到免费档」这种档位漂移就发生了。
		// 实测：deepseek-flash 请求档位=2，主源 #79(tier=2)，备源切到 #74(tier=0)。
		//
		// 这是越权语义问题：用户用档位前缀表达的意图是「只要这一档」，
		// 跨档切换等于替他换了模型等级（付费档可能更贵、免费档质量更差）。
		// 显式档位前缀的调用本来就该「该档没有可用源就失败」，而不是悄悄降档成功。
		cands := a.SourceCandidates(clientModel, tried, SelectCtx{
			KeyType: client.KeyType, UserID: client.UserID, TierMask: &client.EffectiveTierMask, RelayAllowed: client.RelayAllowed, ExtraTierMask: client.ExtraOnlyTierMask(),
			TierHint: tierHint,
		})
		if len(cands) == 0 {
			break
		}
		next := cands[0]
		tried = append(tried, intOf(next, "id"))

		backupBody := copyMap(body)
		backupBody["model"] = SourceMapModel(next, clientModel)
		keys := a.SourceKeysEnabled(intOf(next, "id"))

		// 备源必须用自己的 SourceID 重算 bindCtx（2026-11-23 修复）：
		//
		// bctx.SourceID 是会话绑定的隔离维度。若直接复用主源的 bctx，备源会
		// 读写**主源**的绑定键 → 把备源的密钥 id 写进主源的绑定里，主源下次
		// 读到一把不属于自己的密钥 id，orderKeysBySession 找不到 → 退回随机
		// 顺序 → 账号漂移。这与「绑定键不含源 id」是同一类污染，只是发生在
		// 换源路径上。
		//
		// 只改 SourceID，指纹与消息数沿用（同一段对话不变）。
		nextBctx := bctx
		nextBctx.SourceID = intOf(next, "id")

		// 备源不等待（retryDeadline 零值）
		r := a.trySource(ctx, next, backupBody, stream, clientModel, keys, false, time.Time{}, nextBctx, lastFail)
		if r != nil {
			a.SourceCooldownClear(intOf(next, "id"))
			r.Switched = true
			if r.Model == "" {
				r.Model = clientModel
			}
			return r
		}
	}
	return nil
}

// trySourceKeys 尝试源内所有密钥（随机起始、429 挂起重试）
func (a *App) trySourceKeys(
	ctx context.Context,
	src map[string]any,
	keys []map[string]any,
	body map[string]any,
	stream bool,
	clientModel string,
	bctx bindCtx,
	lastFail **AttemptResult,
	retryDeadline time.Time,
) *FailoverResult {
	// 无密钥：回退到老库 api_key 字段（不重试）
	if len(keys) == 0 {
		keyPlain := a.KeyDecrypt(strOf(src, "api_key"))
		if keyPlain == "" {
			return nil
		}
		at := a.attempt(ctx, src, nil, keyPlain, body, stream)
		if at.OK {
			return &FailoverResult{Result: at, Source: src}
		}
		*lastFail = at
		return nil
	}

	retryRound := 0
	for {
		// 客户端已断开：停止挂起
		select {
		case <-ctx.Done():
			return nil
		default:
		}

		tried := 0
		skipCnt := 0
		skipDegraded := 0
		skipCooling := 0
		skipNoCredit := 0
		// quotaHits 本轮撞「额度耗尽」的密钥数（跳过原因与退避都用它）
		quotaHits := 0
		// skipBusy 本轮因「密钥正被占用」而越过的数量（独占开关生效时）
		skipBusy := 0
		var passFail *AttemptResult
		var roundCodes []int
		netFail := 0

		// 随机起始顺序（负载均摊，避免第一个 Key 先被打爆）
		shuffled := make([]map[string]any, len(keys))
		copy(shuffled, keys)
		if len(shuffled) > 1 {
			shuffleMaps(shuffled)
		}
		// 会话粘性（第 14 条）：该会话已绑定密钥 → 严格锁定，只用它。
		//
		// 必须在洗牌**之后**做，否则洗牌会把锁定结果覆盖掉。
		// 未绑定时保持洗牌顺序（首次请求随机挑一个，然后绑定它）。
		//
		// lockedKeys 记录「本次候选被锁定成单把」的密钥 id。锁定后它的
		// 独占租约必须**豁免**（见下方租约段）：否则本会话上一个请求还占着
		// 租约，本请求就会把自己锁掉，只能返回 429 空等——把「稳定账号」
		// 变成「自己和自己打架」。
		boundKeyID := 0
		lockedKeyID := 0
		if bctx.Affinity && bctx.Fingerprint != "" {
			boundKeyID = a.SessionBindGet(bctx.ClientKeyID, bctx.SourceID, bctx.Fingerprint, bctx.MsgCount)
			if boundKeyID > 0 {
				if locked := orderKeysBySession(shuffled, boundKeyID); locked != nil {
					shuffled = locked
					lockedKeyID = boundKeyID
				}
				// locked == nil：绑定的密钥已不在候选（被停用/删除）→
				// 保持洗牌顺序重新挑一把，成功后覆盖绑定（见下方 SessionBindSet）。
			}
		}
		// 诊断日志（2026-11-23）：用户反馈「开了粘性仍偶尔换账号」，需要能区分
		// 「未绑定→随机挑」「绑定的密钥被跳过→顺位换人」两种情形。
		// 只在粘性开启时输出（粘性关闭时这行毫无意义且会刷屏）。
		if bctx.Affinity {
			hit := "否"
			if boundKeyID > 0 && len(shuffled) > 0 && intOf(shuffled[0], "id") == boundKeyID {
				hit = "是"
			}
			lockTxt := "否"
			if lockedKeyID > 0 {
				lockTxt = "是"
			}
			log.Printf("会话粘性: key=%d src=%d fp=%s msgs=%d bound=%d 命中=%s 锁定=%s 首选=%d 候选=%d",
				bctx.ClientKeyID, bctx.SourceID, truncateRunes(bctx.Fingerprint, 8),
				bctx.MsgCount, boundKeyID, hit, lockTxt, firstKeyID(shuffled), len(shuffled))
		}

		for _, sk := range shuffled {
			keyID := intOf(sk, "id")

			// 连续失败超限：自动降级跳过
			if intOf(sk, "consecutive_fail") >= SourceKeyMaxFail {
				skipCnt++
				skipDegraded++
				if passFail == nil {
					passFail = &AttemptResult{
						Error: "key id=" + itoa(keyID) + "（" + strOf(sk, "note") + "）连续失败 " +
							itoa(intOf(sk, "consecutive_fail")) + " 次已降级",
					}
				}
				continue
			}
			// 本分钟内已撞过限流：跳过
			if a.KeyCooldownActive(keyID) {
				skipCnt++
				skipCooling++
				if passFail == nil {
					passFail = &AttemptResult{
						HTTP: 429, Error: "密钥正在限流冷却",
						RetryAfter: keyCdSecondsToNextMinute(),
					}
				}
				continue
			}
			// 今日额度已耗尽：直接越过，等到刷新时刻（不进 Retry-After 计算，
			// 因为那可能是几小时——让客户端等这么久毫无意义）
			if a.QuotaCooldownActive(keyID) {
				skipCnt++
				quotaHits++
				if passFail == nil {
					passFail = &AttemptResult{
						HTTP: 429, Error: "该账号今日额度已用完，等待刷新",
						RetryAfter: 60,
					}
				}
				continue
			}
			// 密钥独占（第 14 条）：该密钥正被另一个请求使用 → 本轮越过它。
			//
			// 「正在被使用」用 Redis 租约表达（SetNX 抢，TTL 兜底，持有期间续期）。
			// 目的：避免并发请求同时打在同一个账号上，把该账号的每日额度迅速打满
			// （WorkBuddy 这类一天有限额的渠道尤其明显）。
			//
			// 注意顺序：必须在「积分/额度检查」之后、真正发请求之前抢租约，
			// 因为发请求前才知道这个密钥是不是真的可用。
			var leaseStop chan struct{}
			if bctx.Exclusive {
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
				exempt := lockedKeyID > 0 && keyID == lockedKeyID
				if !exempt && !a.KeyLeaseAcquire(keyID) {
					skipCnt++
					skipBusy++
					if passFail == nil {
						passFail = &AttemptResult{
							HTTP: 429, Error: "该账号正在处理其它请求（密钥独占中）",
							RetryAfter: 2,
						}
					}
					continue
				}
				if !exempt {
					leaseStop = make(chan struct{})
					// 长回答/流式可能持续数分钟，租约要一直续着，否则中途被别的请求挤进来
					go a.KeyLeaseRenewLoop(keyID, leaseStop)
					// 本函数可能通过多条路径 return，统一用 defer 保证释放
					defer func(id int, stop chan struct{}) {
						close(stop)
						a.KeyLeaseRelease(id)
					}(keyID, leaseStop)
				}
			}

			keyPlain := a.KeyDecrypt(strOf(sk, "key_value"))
			if keyPlain == "" {
				continue
			}

			tried++
			// 若该源此前已探测出「不认某些非标准字段」，这里预先剥离再发，
			// 避免每个请求都先撞一次 400 才降级（省掉一次必然失败的往返）。
			// 没有记录时返回 nil，body 原样使用——支持这些字段的源不受影响。
			sendBody := body
			if stripped := a.PreStripKnownFields(body, intOf(src, "id")); stripped != nil {
				sendBody = stripped
			}
			at := a.attempt(ctx, src, sk, keyPlain, sendBody, stream)

			// 上游明确拒绝「关闭思考」：不是网关翻译错了，而是该源确实没这能力。
			// 记住它，后续请求直接在准备阶段拒绝，不再白打一次上游。
			if !at.OK && at.HTTP == 400 && ThinkingDisableRejected(at.Body) {
				a.recordThinkingDisableUnsupported(intOf(src, "id"), clientModel)
				at.Error = "该渠道不支持关闭思考（上游原文：" +
					truncateRunes(string(at.Body), 120) + "）"
			}

			// 上游点名了**正确的思考形态**（实测 AMD 源原文：
			//   "thinking" is not supported ... Use "reasoning_effort" ...
			//    to control thinking.）：先把请求转换过去重试，而不是直接剥离。
			//
			// 为什么要插在剥离之前：剥离只能让请求跑通，**思考控制彻底丢失**
			// ——客户端要的开关与档位全部作废，只是不再报错。而错误信息本身
			// 已说明「换成 reasoning_effort 就能表达同一意图」，转换明显更优：
			// 既保证请求可用，又保住用户意图。转不了才落到下面的剥离级。
			if !at.OK && at.HTTP == 400 {
				if form := suggestFormFromError(string(at.Body)); form != "" {
					if converted := ConvertBodyToForm(body, form); converted != nil {
						if retry := a.attempt(ctx, src, sk, keyPlain, converted, stream); retry.OK || retry.HTTP != 400 {
							at = retry
							// 这是 400 换来的第一手形态事实，比基线猜测可靠，
							// 记下来让后续同源请求在准备阶段就按对形态渲染。
							a.recordSuggestedForm(intOf(src, "id"), clientModel, form)
						}
					}
				}
			}

			// 上游 400 且错误像参数问题：逐级降级重试。
			//
			// 为什么要「逐级」而不是一次砍到底（2026-11-23 实测结论）：
			// 不同上游对非标准字段的容忍度差别很大。实测同一份带
			// {preserve_thinking:true, reasoning_effort:"low"} 的请求：
			//   deepseek-v4-flash / glm / spark / agnes → 200（忽略不认识的字段）
			//   moss(api.mosi.cn)                      → 400（严格校验，多一个就整体拒绝）
			// 所以不能一律删字段（会白白丢掉支持上游的能力，比如宝塔 Agent
			// 靠 preserve_thinking 拿思考过程），正确做法是「先原样试，
			// 被拒了再逐步剥离最可疑的非标准字段」，谁支持就留给谁。
			//
			// 三级降级，每级只在上一次仍 400 时才继续：
			//   ① 清洗 messages（去 reasoning_content / 空 assistant）
			//   ② 再剥离非标准顶层字段（preserve_thinking 等）
			//   ③ 最后才放弃（交给客户端，见下面的短路返回）
			if !at.OK && at.HTTP == 400 && upstreamInvalidParam(string(at.Body)) {
				// ① 清洗消息
				if cleanBody := sanitizeChatMessages(body); cleanBody != nil {
					if retry := a.attempt(ctx, src, sk, keyPlain, cleanBody, stream); retry.OK || retry.HTTP != 400 {
						at = retry
					}
				}
				// ② 仍 400：剥离上游可能不认的非标准字段，再试一次
				if !at.OK && at.HTTP == 400 {
					if stripped, removed := StripUnsupportedFields(body); stripped != nil {
						if retry := a.attempt(ctx, src, sk, keyPlain, stripped, stream); retry.OK || retry.HTTP != 400 {
							at = retry
							// 记录该源实际不认这些字段，供后续同源请求直接预剥离，
							// 避免每次都要先撞一次 400 才降级。
							a.markUnsupportedFields(intOf(src, "id"), removed)
						}
					}
				}
			}

			if at.OK {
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
					a.SessionBindSet(bctx.ClientKeyID, bctx.SourceID, bctx.Fingerprint, keyID, bctx.MsgCount)
				}
				return &FailoverResult{Result: at, Source: src, SourceKey: sk}
			}

			// 上游 400 参数错误：**立即短路，不再换密钥、不再换备源、不冷却源**。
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
			if at.HTTP == 400 {
				at.LastSource = src
				at.LastKey = sk
				// 400 直接返回客户端，所以这里必须给出脱敏文案
				// （否则上层只能回落到「上游请求失败，请稍后重试」，
				//  用户就不知道是自己的参数要改）。
				at.ClientMessage = a.publicFailMessage(at, clientModel, stream)
				return &FailoverResult{Result: at, Source: src, SourceKey: sk}
			}

			// 额度耗尽（402 或响应体命中关键词）：不是限流，等到每日刷新时刻才恢复。
			// 必须在「限流码」判断**之前**并且互斥：402 命中额度就不该再按 60 秒冷却。
			if QuotaExhausted(src, at.HTTP, at.Body) {
				if sec := a.QuotaCooldownMark(src, keyID); sec > 0 {
					passFail = at
					passFail.QuotaExhausted = true
					passFail.LastKey = sk
					passFail.LastSource = src
					roundCodes = append(roundCodes, at.HTTP)
					quotaHits++
					// 本轮该密钥直接越过，继续试下一把
					continue
				}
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
				if isLongRateLimit(at.RetryAfter, at.Body) {
					sec := a.LongRateLimitMark(src, keyID, at.RetryAfter)
					log.Printf("日级限流：key=%d src=%d 冷却 %ds（Retry-After=%ds），不再按 60 秒循环重打",
						keyID, intOf(src, "id"), sec, at.RetryAfter)
					passFail = at
					passFail.QuotaExhausted = true
					passFail.LastKey = sk
					passFail.LastSource = src
					roundCodes = append(roundCodes, at.HTTP)
					quotaHits++
					continue
				}
				a.KeyCooldownMark(keyID, nil)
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
				a.KeyCooldownMark(keyID, nil)
			}

			// 流式：仅 2xx 且已输出内容才短路（避免客户端收到两段回复）
			if stream && at.HTTP > 0 && at.HTTP < 400 && !at.NoContent {
				return &FailoverResult{Result: at, Source: src, SourceKey: sk}
			}

			passFail = at
			// 记住最后一次真正发出请求的密钥：失败落日志时要写进
			// request_logs.source_key_id / source_key_note，否则排查时
			// 只知道「源内 N 个密钥均失败」，不知道是哪把 key。
			passFail.LastKey = sk
			// 同时记住「最后失败在哪个源」：failover 可能已换到备源，
			// 而落库用的 Source 是初始选源，不记这个就会张冠李戴（见字段注释）。
			passFail.LastSource = src
			roundCodes = append(roundCodes, at.HTTP)

			// 连续 2 个 key 无 HTTP 响应：整条源可能有问题，停止本轮
			if at.HTTP == 0 {
				netFail++
			} else {
				netFail = 0
			}
			if netFail >= 2 {
				passFail.Error += "（连续 2 个密钥均无响应，已停止重试本源的其余密钥）"
				break
			}
		}

		// 本轮没有任何密钥真正发出请求（全部在冷却中）
		if tried == 0 && skipCnt > 0 && passFail != nil {
			// Retry-After 用「最早恢复的 key 还剩多少秒」而不是笼统的「到下一分钟」：
			// 后者上限 60 秒，可能让客户端多等近一倍时间。
			passFail.RetryAfter = keyCdSecondsToNextMinute()
			// 只因「独占占用」而不可用：等 1-3 秒就有机会，不必让客户端等满一分钟
			if skipBusy > 0 && skipCooling == 0 && quotaHits == 0 {
				passFail.RetryAfter = 2
			}
			if skipCooling > 0 {
				ids := make([]int, 0, len(keys))
				for _, k := range keys {
					ids = append(ids, intOf(k, "id"))
				}
				if rem := a.KeyCooldownMinRemaining(ids); rem > 0 {
					passFail.RetryAfter = rem
				}
			}

			// 全部 key 都不可用：**直接返回 429，不在请求内挂起等待**。
			//
			// 为什么改掉旧的「精确等待最早恢复的 key」：高并发下（实测 20 并发）
			// 请求是同时涌入的，冷却尚未建立时全部进入这里，然后每个请求各自
			// 等 22 秒、重试、发现仍在冷却、再等，累积到 54 秒才失败。
			// 而客户端拿到 Retry-After 自行退避，比在服务端挂起体验好得多——
			// 挂起期间还占着连接与 goroutine（PHP 侧是占 FPM worker，问题更大）。
			//
			// 注意与「本轮真的打过上游、全部 429」区分：那种情况在下面
			// allRateLimited 分支里按 55 秒预算挂起重试（流式与非流式一致）。
			// 这里则是「一进来就知道没 key 可用」，等也没意义 → 立即 429。

			// 全部积分用完：不是限流，等也不会恢复
			if skipNoCredit > 0 && skipCooling == 0 && skipDegraded == 0 {
				passFail.Error = "该渠道账号积分已全部用完，暂不请求（签到或充值拿到积分后自动恢复）"
				passFail.ClientMessage = modelTxtFor(clientModel) +
					"服务暂时不可用，请稍后重试或联系管理员"
				*lastFail = passFail
				return nil
			}

			// 全部额度耗尽：等到刷新时刻才恢复，可能是几小时，不能报「稍后重试」误导
			if quotaHits > 0 && skipCooling == 0 && skipDegraded == 0 {
				passFail.HTTP = 429
				passFail.QuotaExhausted = true
				passFail.Error = "源内账号今日额度均已用完，等待上游额度刷新（源「" +
					strOf(src, "name") + "」#" + itoa(intOf(src, "id")) + "，刷新整点 " +
					itoa(QuotaResetHour(src)) + ":00）"
				passFail.ClientMessage = modelTxtFor(clientModel) +
					"今日额度已用完，请稍后重试或明天再来"
				*lastFail = passFail
				return nil
			}

			why := []string{}
			if skipDegraded > 0 {
				why = append(why, "连续失败已临时降级")
			}
			if skipCooling > 0 {
				why = append(why, "限流冷却")
			}
			if quotaHits > 0 {
				why = append(why, "今日额度已用完")
			}
			if skipNoCredit > 0 {
				why = append(why, "账号积分已用完")
			}
			if skipBusy > 0 {
				why = append(why, "账号正在处理其它请求")
			}
			// 全部不可用时统一回 429：客户端（含 SDK）按 429 会退避重试，
			// 按 503 则会认为「服务挂了」直接报错给用户。
			passFail.HTTP = 429
			passFail.Error = "源内密钥均暂不可用（" + strings.Join(why, " + ") + "），约 " +
				itoa(passFail.RetryAfter) + " 秒后自动重试"
			// 对外文案：只说要等多久，不提「密钥/积分/降级」这些内部状态
			passFail.ClientMessage = modelTxtFor(clientModel) +
				"请求过于频繁，请约 " + itoa(maxInt(1, passFail.RetryAfter)) + " 秒后重试"
			*lastFail = passFail
			return nil
		}

		// 汇总本轮结果
		if passFail != nil {
			*lastFail = passFail
			if tried > 0 {
				// 必须是「最后真正尝试的那把 key」，不能取 keys[0]：
				// 密钥是随机起始顺序试的，取列表第一个会报错报成一把
				// 根本没被尝试的 key，排查时直接找错对象。
				who := "未知"
				note := ""
				last := passFail.LastKey
				if last == nil {
					for _, k := range keys {
						if intOf(k, "id") > 0 {
							last = k
							break
						}
					}
				}
				if last != nil {
					who = "key#" + itoa(intOf(last, "id"))
					note = strings.TrimSpace(strOf(last, "note"))
				}
				skipTxt := ""
				if skipCnt > 0 {
					skipTxt = "，" + itoa(skipCnt) + " 个已降级跳过"
				}
				hint := UpstreamFailHint(string(passFail.Body))
				detail := ""
				if hint != "" {
					detail = "（" + hint + "）"
				}
				// 源名 + 实际发给上游的模型名：用户报障时最常问的就是
				// 「到底调的是哪个模型、走的哪个源」，这些必须直接可读。
				where := ""
				if name := strings.TrimSpace(strOf(src, "name")); name != "" {
					where = "源「" + name + "」"
					if sid := intOf(src, "id"); sid > 0 {
						where += "#" + itoa(sid)
					}
					where += " "
				}
				if m := strings.TrimSpace(strOf(body, "model")); m != "" {
					where += "模型 " + m + "："
				}
				// passFail.Error 在「上游返回了 HTTP 错误但没有网络错误」时是空串
				// （attempt 只在 res.Err != nil 时才填 Error）。这种情况直接展示
				// 上游 HTTP 状态码，不要留一个空的消息再接括号提示。
				reason := strings.TrimSpace(passFail.Error)
				if reason == "" {
					if passFail.HTTP > 0 {
						reason = "上游返回 HTTP " + itoa(passFail.HTTP)
					} else {
						reason = "上游请求失败"
					}
				}
				passFail.Error = "源内 " + itoa(tried) + " 个密钥均失败" + skipTxt +
					"，最后尝试 " + who + "（" + note + "）：" + where + reason + detail

				// 对外文案：**不暴露**源名/源id/密钥id/上游真实模型名。
				//
				// where 里的模型名是 body["model"]，即已按源映射过的**真实上游名**
				// （如 nex-n2.6-2026-11-05）。而用户请求的是别名（如 deepseek-flash），
				// 把上游真名回给他等于泄露渠道结构。这里统一用 clientModel。
				passFail.ClientMessage = a.publicFailMessage(passFail, clientModel, stream)
			}
		}

		// 挂起重试的判定（2026-11-23 按需求放宽）
		//
		// 旧口径：只有「本轮尝试过的**每个**密钥都返回限流码」才挂起。
		// 问题是上游的失败形态远不止限流码：401/403（密钥被临时风控）、
		// 5xx（上游抖动）、网络错误（http=0）都会让本轮全部失败，而旧逻辑
		// 对它们一律不重试，直接抛给客户端——但换个密钥、等几秒往往就好了。
		//
		// 新口径：只要本轮**真的发出过请求**、且失败原因里**没有**客户端参数类错误
		// （400 已在上面短路返回，这里不会出现），就按挂起预算重试。
		//
		// 为什么排除「客户端参数类」：换密钥、等几秒都不会改变上游对同一份
		// body 的判断，重试只是把同一个错误延迟几秒再返回。
		allUpstreamFailed := tried > 0
		if allUpstreamFailed {
			for _, code := range roundCodes {
				if isClientFaultCode(code) {
					allUpstreamFailed = false
					break
				}
			}
		}
		if allUpstreamFailed && !retryDeadline.IsZero() {
			remaining := int(time.Until(retryDeadline).Seconds())
			if remaining > 0 {
				retryRound++
				ids := make([]int, 0, len(keys))
				for _, k := range keys {
					ids = append(ids, intOf(k, "id"))
				}
				// 等待时长优先级：密钥冷却剩余 → 上游给的 Retry-After → 固定探测间隔
				wait := a.KeyCooldownMinRemaining(ids)
				if wait < 1 && passFail != nil && passFail.RetryAfter > 0 {
					wait = passFail.RetryAfter
				}
				if wait < 1 {
					if retryRound == 1 {
						wait = SourceKeyRetryFirstWait
					} else {
						wait = SourceKeyRetryProbeWait
					}
				}
				// 额度耗尽/积分用完这类「等到明天才恢复」的冷却：挂起期间不会恢复，
				// 直接放弃等待（否则会白等满 55 秒再返回同一个错误）。
				if quotaHits > 0 && a.QuotaCooldownMinRemaining(ids) >= remaining {
					return nil
				}
				if wait > remaining {
					wait = remaining
				}
				select {
				case <-ctx.Done():
					return nil
				case <-time.After(time.Duration(wait) * time.Second):
				}
				continue
			}
		}
		return nil
	}
}

// isClientFaultCode 该状态码是否属于「客户端请求本身有问题」
//
// 400 已在调用点短路；这里再列出同族的 422（语义校验失败）与 413（请求体过大）：
// 它们都是「改请求才有用」，换密钥/等待都不会变好。
// 401/403 刻意**不**算客户端错：换一把 key 常常就好了。
func isClientFaultCode(code int) bool {
	switch code {
	case 400, 413, 422:
		return true
	}
	return false
}

// isUpstreamNonClientError 是否属于「上游侧临时问题」，应当换密钥重试
//
// 覆盖：鉴权失败（换 key 可能有效）、上游 5xx、网络无响应（http=0）、
// 以及 404（该密钥所属账号未开通此模型——同一源的其它 key 可能开通了）。
// 明确排除客户端参数错误（见 isClientFaultCode）。
func isUpstreamNonClientError(code int) bool {
	if code == 0 {
		return true // 网络错误/无响应
	}
	if isClientFaultCode(code) {
		return false
	}
	if code == 401 || code == 403 || code == 404 {
		return true
	}
	return code >= 500
}

// attempt 单次上游请求
// firstKeyID 取密钥列表首项的 id（仅用于诊断日志；空列表返回 0）
func firstKeyID(keys []map[string]any) int {
	if len(keys) == 0 {
		return 0
	}
	return intOf(keys[0], "id")
}

func (a *App) attempt(ctx context.Context, src map[string]any, sk map[string]any, keyPlain string, body map[string]any, stream bool) *AttemptResult {
	// 源级分钟限流计数：**只在这里计数**，这是唯一真正发往上游的出口。
	//
	// 不能放在选源阶段（SourceCandidates 遍历候选时）：那里每遍历一个源就会
	// 记一次，等于「一次用户请求消耗 N 个源的配额」，兜底源越多耗尽越快，
	// 最终所有源同时越线 → 503「没有可用的 API 源」。
	// 详见 cooldown.go 的 SourceRateLimited 注释。
	a.RateHitSource(intOf(src, "id"))
	// WorkBuddy 等渠道需要 key id 才能把刷新后的 token 回写到对应 source_keys 行
	if sk != nil {
		src = copyMap(src)
		src["_key_id"] = intOf(sk, "id")
	}
	up, err := a.BuildRequest(src, keyPlain, body, stream)
	if err != nil {
		return &AttemptResult{Error: err.Error()}
	}
	sentAt := time.Now()
	res := a.ForwardOnceCtx(ctx, src, up, stream)
	respAt := time.Now()
	at := &AttemptResult{
		OK:         res.Err == nil && res.HTTP >= 200 && res.HTTP < 300,
		HTTP:       res.HTTP,
		Body:       res.Body,
		RetryAfter: res.RetryAfter,
		Duration:   res.Duration,
		SentAt:     sentAt,
		RespAt:     respAt,
	}
	// 保留实际发往上游的请求体，供 payload_log 落盘排查。
	//
	// 2026-11-23 修复（Bug：后台开了「请求载荷落盘」，有的请求能看原始请求、
	// 有的不能）：此前只在 `!at.OK`（失败）时赋值，于是**成功的请求 Body 恒为
	// nil** → LogRequest 里 body/errBody 都是 nil → PayloadWrite 直接返回空
	// → payload_path 为空 → 列表里没有「查看请求」按钮。
	// 表现就是「失败的能看、成功的一律不能看」，而排查问题时最需要看的
	// 恰恰是成功请求到底发了什么参数。
	//
	// 代价控制：只有开关打开时才保留（开关关闭时保留纯属浪费内存，
	// 此时日志只写库里截断的错误体）；且只保留本次请求的一份引用，
	// 请求结束即释放，不是常驻。
	if !at.OK || a.PayloadLogEnabled() {
		at.Payload = up.Payload
	}
	if res.Err != nil {
		at.Error = res.Err.Error()
		at.OK = false
	}
	if res.StreamBody != nil {
		at.StreamBody = res.StreamBody
		// 2xx 但流式尚未产出：由上层读取时再判定 no_content
	}
	return at
}

// cooldownOnFailure 源彻底失败后的冷却回写
//
// 只有限流 / 401 / 403 / 5xx 才冷却；400 参数错、http=0 网络错不冷却
// （参数错是客户端问题，网络错已经在密钥层处理过，冷却源会让好源被长期误封）。
func (a *App) cooldownOnFailure(src map[string]any, fail *AttemptResult) {
	if fail == nil {
		return
	}
	srcID := intOf(src, "id")
	switch {
	case fail.QuotaExhausted:
		// 额度耗尽**不在源级冷却**：密钥级已经按「刷新时刻」冷却了，
		// 而源级冷却的语义是「这个源本身坏了」。若也把源锁到明天，
		// 同源其它还有额度的账号（多账号渠道）会被一并砍掉。
		// 这里只留痕（供后台展示），不设 cooldown_until。
		until := a.QuotaResetAt(src).Format("2006-01-02 15:04:05")
		a.DB.Exec("UPDATE api_sources SET quota_exhausted_until = ? WHERE id = ?", until, srcID)
		a.l1.del("sources_enabled")
	case fail.HTTP == 401 || fail.HTTP == 403:
		// 同样 403，性质可能完全不同，冷却时长要区分：
		//
		//   a) 凭据真失效（Key 被撤销/写错）→ 长冷却，等管理员换 Key
		//   b) 账号未完成验证/未实名/额度需激活 → 换 Key 也没用，
		//      问题在账号面板侧，冷却多久都是白等，反而不必要地砍掉一个兜底源
		//
		// 实测案例（2026-11-22，源「麦块」#75）：上游返回
		//   403「免费会员需要先验证 QQ 才能调用模型」
		// 按旧逻辑一律冷却 1800 秒（30 分钟），而 deepseek-flash 只有 5 个源兜底，
		// 砍掉一个就少了 20% 容量，期间更容易 503。
		// 这类 403 给短冷却即可：验证完成后立刻恢复，也让管理员能持续看到它失败。
		if isAccountVerification403(fail.Body) {
			a.SourceCooldownMark(srcID, 120, "账号待验证")
		} else {
			a.SourceCooldownMark(srcID, sourceCooldownAuthSeconds, "凭据失效")
		}
	case fail.HTTP >= 500:
		sec := a.SourceCooldownSeconds(srcID, 0)
		a.SourceCooldownMark(srcID, sec, "上游故障")
	case RateLimitCodes(src)[fail.HTTP]:
		// 限流冷却：分钟级固定 ≤60 秒，**不走 60/300/900 退避阶梯**；
		// 日级限流则按上游要求长锁（2026-11-23 修复封号风险）。
		//
		// 为什么分钟级不能走阶梯（PHP 侧实测结论）：限流 1~2 分钟即恢复；
		// 密钥级冷却已精确到「下一分钟窗口」，源级只需短冷却即可。走阶梯会让
		// 同一源连续几次限流后被锁死 5~15 分钟，而本项目常见「一个模型只有
		// 1 个源」的部署形态，锁源等于整个模型不可用。
		//
		// 但日级限流必须长锁：60 秒后重打 24 小时限流的源，等于持续冲击
		// 已被限制的账号，实测后果是封号。
		sec := fail.RetryAfter
		if isLongRateLimit(fail.RetryAfter, fail.Body) {
			// 日级：按上游要求锁（上限 24 小时），不再压到 60 秒
			if sec <= 0 {
				sec = a.QuotaCooldownSeconds(src) // 上游没给时间 → 锁到下次刷新
			}
			if sec > 86400 {
				sec = 86400
			}
			if sec < 1 {
				sec = 1
			}
			a.SourceCooldownMark(srcID, sec, "日级限流 HTTP "+itoa(fail.HTTP))
			break
		}
		if sec <= 0 {
			sec = 60
		}
		if sec > 60 {
			sec = 60
		}
		if sec < 1 {
			sec = 1
		}
		a.SourceCooldownMark(srcID, sec, "限流 HTTP "+itoa(fail.HTTP))
	}
}

// modelTxtFor 对外文案的模型前缀（空则不加）
//
// 统一用**客户端请求的模型名**（别名），绝不用已映射的上游真名。
func modelTxtFor(clientModel string) string {
	if m := strings.TrimSpace(clientModel); m != "" {
		return "模型 " + m + " "
	}
	return ""
}

// publicFailMessage 生成可以安全返回给 API 调用方的错误文案
//
// 原则：说清「谁能修、怎么修」，但不泄露后端结构。
//
// 绝不能出现在对外文案里的东西：
//   - 源名称 / 源 id（暴露渠道商）
//   - 密钥 id / 密钥备注（暴露账号信息）
//   - 上游真实模型名（用户请求的是别名，真名属于内部实现）
//
// 可以说的：HTTP 状态码、客户端自己请求的模型别名、可操作的提示。
func (a *App) publicFailMessage(fail *AttemptResult, clientModel string, stream bool) string {
	if fail == nil {
		return "上游请求失败，请稍后重试"
	}
	modelTxt := ""
	if m := strings.TrimSpace(clientModel); m != "" {
		modelTxt = "模型 " + m + " "
	}

	switch {
	case fail.HTTP == 400:
		// 参数错是客户端能自己修的问题，明确说出来，但只提他请求的模型名。
		//
		// 关键：必须**告诉调用方怎么做**，不能只丢一句「参数不被接受」。
		// 网关已经尽力转换过（转换失败才会走到这里），所以指引的重点是
		// 「谁去改、改哪个开关」——否则客户端只能瞎试。
		//
		// 认出了具体原因就只给那一条指引，不要再缀一句泛泛的「检查字段结构」：
		// 两句并列会让用户不知道该照哪句做。
		if hint := a.paramHintFor(fail); hint != "" {
			return modelTxt + "请求参数不被上游接受（HTTP 400）。" + hint
		}
		return modelTxt + "请求参数不被上游接受（HTTP 400）。" +
			"请检查 messages/tools 等字段结构，或联系管理员"
	case fail.HTTP == 401 || fail.HTTP == 403:
		return modelTxt + "当前渠道拒绝访问（HTTP " + itoa(fail.HTTP) + "），请联系管理员检查渠道配置"
	case fail.HTTP == 404:
		return modelTxt + "在上游不存在（HTTP 404），请联系管理员"
	case fail.HTTP == 413:
		return modelTxt + "请求体过大（HTTP 413），请缩短对话历史或减少附带内容"
	case fail.HTTP == 429:
		sec := fail.RetryAfter
		if sec < 1 {
			sec = 60 // 上游没给 Retry-After：按一分钟窗口兜底
		}
		return modelTxt + "请求过于频繁，已触发限流，请约 " + itoa(sec) + " 秒后重试"
	case fail.HTTP >= 500:
		return modelTxt + "服务暂时不可用（HTTP " + itoa(fail.HTTP) + "），请稍后重试"
	case fail.HTTP == 0:
		return modelTxt + "网络异常或上游无响应，请稍后重试"
	}
	if fail.HTTP > 0 {
		return modelTxt + "请求失败（HTTP " + itoa(fail.HTTP) + "），请稍后重试"
	}
	return modelTxt + "请求失败，请稍后重试"
}

// isAccountVerification403 判断 403 是否属于「账号未完成验证」而非「凭据失效」
//
// 两者对冷却策略的要求完全不同：
//   - 凭据失效 → 必须长时间冷却，避免反复拿废 Key 打上游（也提醒管理员换 Key）
//   - 账号待验证 → 换 Key 无效，问题在账号面板侧；给短冷却，验证完成后立即恢复
//
// 命中的关键词都来自上游真实原文，例如：
//
//	「免费会员需要先验证 QQ 才能调用模型」
//	「账号未实名」「请完成实名认证」
//	「需要先激活」「额度已用尽，请充值」
//
// 判据刻意用「包含」而非精确匹配：各家上游文案不统一，且会改措辞；
// 宁可漏判（退化为旧的 30 分钟冷却）也不要误判（把真失效当作待验证）。
func isAccountVerification403(body []byte) bool {
	if len(body) == 0 {
		return false
	}
	// 只检查前 4KB：错误响应通常很短，避免为一条错误把大响应体全文转小写
	s := strings.ToLower(string(truncateBytes(body, 4096)))
	for _, kw := range []string{
		"验证 qq", "验证qq", "qq 未验证", "qq未验证",
		"未实名", "实名认证", "实名验证",
		"请先验证", "请先激活", "需要先验证", "需要先激活",
		"账号未激活", "账号待验证", "额度已用尽",
	} {
		if strings.Contains(s, kw) {
			return true
		}
	}
	return false
}

// truncateBytes 截断字节切片（不切断 UTF-8 多字节字符的中间位置）
func truncateBytes(b []byte, n int) []byte {
	if len(b) <= n {
		return b
	}
	// 从 n 往回找第一个 UTF-8 起始字节（最高两位不是 10xxxxxx）
	i := n
	for i > 0 && b[i]&0xC0 == 0x80 {
		i--
	}
	return b[:i]
}

// sourceOtherModels 源内除当前模型外的其它模型
func sourceOtherModels(src map[string]any, current string) []string {
	models := jsonStrings(strOf(src, "models"))
	out := make([]string, 0, len(models))
	for _, m := range models {
		if m != "*" && m != current {
			out = append(out, m)
		}
	}
	return out
}

// shuffleMaps 洗牌（Fisher-Yates）
func shuffleMaps(list []map[string]any) {
	n := len(list)
	for i := n - 1; i > 0; i-- {
		j := randIndex(i + 1)
		list[i], list[j] = list[j], list[i]
	}
}

// upstreamInvalidParam 上游错误体是否像「参数不合法」
func upstreamInvalidParam(body string) bool {
	low := strings.ToLower(body)
	for _, kw := range []string{
		"invalid_parameter", "invalid_request", "invalid params", "invalid_parameter_value",
		"unsupported_parameter", "inference request is invalid", "invalidargument",
	} {
		if strings.Contains(low, kw) {
			return true
		}
	}
	return false
}

// sanitizeChatMessages 清洗消息（去掉 reasoning_content、assistant 的 null content 改空串、
// 丢弃既无 content 又无 tool_calls 的空 assistant）。返回 nil 表示无需清洗。
func sanitizeChatMessages(body map[string]any) map[string]any {
	msgs, ok := body["messages"].([]any)
	if !ok {
		return nil
	}
	changed := false
	out := make([]any, 0, len(msgs))
	for _, m := range msgs {
		mm, ok := m.(map[string]any)
		if !ok {
			out = append(out, m)
			continue
		}
		if _, has := mm["reasoning_content"]; has {
			delete(mm, "reasoning_content")
			changed = true
		}
		role, _ := mm["role"].(string)
		if role == "assistant" {
			if c, ok := mm["content"]; !ok || c == nil {
				mm["content"] = ""
				changed = true
			}
			// 既无 content 又无 tool_calls 的空 assistant：丢弃
			hasContent := false
			if c, ok := mm["content"].(string); ok && c != "" {
				hasContent = true
			}
			_, hasTC := mm["tool_calls"]
			if !hasContent && !hasTC {
				changed = true
				continue
			}
		}
		out = append(out, mm)
	}
	if !changed {
		return nil
	}
	cp := copyMap(body)
	cp["messages"] = out
	return cp
}

// UpstreamFailHint 从上游错误体提取可读原因
//
// 顺序有讲究：**具体原因必须先于宽泛关键词**。
// 历史 bug：`{"tool", "工具定义不被上游接受"}` 用了极宽的关键词 "tool"，
// 且排在 model_not_found / rate_limit 之前 —— 于是上游返回
// 「Model xxx is at capacity」这类错误体（其中可能含 tools 字段回显）
// 也会被判成「工具定义不被上游接受」，真实原因被彻底掩盖。
// 现在：精确短语在前，宽泛词在后，且 "tool" 只匹配工具相关的明确表述。
func UpstreamFailHint(body string) string {
	if body == "" {
		return ""
	}
	low := strings.ToLower(body)
	type kw struct{ key, hint string }
	for _, k := range []kw{
		// —— 精确短语优先 ——
		{"model_concurrency_rate_limit", "上游模型并发已达上限"},
		{"model is at capacity", "上游模型并发已达上限"},
		{"is at capacity", "上游模型并发已达上限"},
		{"model_not_found", "上游无此模型"},
		{"model not found", "上游无此模型"},
		{"is not available", "上游无此模型（或该模型未开通）"},
		{"does not exist", "模型不存在"},
		{"context length exceeded", "上下文长度超限"},
		{"context length", "上下文长度超限"},
		{"context_length", "上下文长度超限"},
		{"maximum context", "上下文长度超限"},
		{"too many tokens", "token 数量超限"},
		{"max_tokens", "max_tokens 参数超限"},
		{"insufficient", "上游额度不足"},
		{"quota", "上游额度不足"},
		{"rate_limit", "上游限流"},
		{"rate limit", "上游限流"},
		{"too many requests", "上游限流"},
		{"unauthorized", "上游鉴权失败"},
		{"invalid api key", "上游密钥无效"},
		{"invalid_api_key", "上游密钥无效"},
		// —— 工具相关：必须出现明确表述，避免 "tool" 误伤 ——
		{"tool definition", "工具定义不被上游接受"},
		{"tools is not supported", "该模型不支持工具调用"},
		{"tool is not supported", "该模型不支持工具调用"},
		{"does not support tools", "该模型不支持工具调用"},
		{"unsupported tool", "工具定义不被上游接受"},
		{"invalid tool", "工具定义不合法"},
		{"tool_choice", "tool_choice 参数不被接受"},
		{"function calling", "该模型不支持函数调用"},
	} {
		if strings.Contains(low, k.key) {
			return k.hint
		}
	}
	return ""
}
