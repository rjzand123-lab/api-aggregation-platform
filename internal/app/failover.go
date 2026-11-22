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

	// 三段耗时绝对时间点（落 request_logs 的 recv_at/sent_at/resp_at）。
	// 只有 Duration 总耗时无法区分瓶颈在网络、上游还是自身处理。
	SentAt time.Time
	RespAt time.Time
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
) *FailoverResult {
	recvAt := time.Now()
	keys := a.SourceKeysEnabled(intOf(src, "id"))

	// 先看还有没有别的源能接：有 → 本源内最多等 0 秒就切备源
	altCount := 0
	if cands := a.SourceCandidates(clientModel, []int{intOf(src, "id")}, SelectCtx{
		KeyType: client.KeyType, UserID: client.UserID, TierMask: &client.TierMask,
	}); len(cands) > 0 {
		altCount = len(cands)
	}
	retryMax := SourceKeyRetryMax
	if altCount > 0 {
		retryMax = 0 // 有备源可切时完全不等待
	}
	retryDeadline := time.Time{}
	if stream && retryMax > 0 {
		retryDeadline = time.Now().Add(time.Duration(retryMax) * time.Second)
	}

	var lastFail *AttemptResult

	// ① 优先源
	if r := a.trySource(ctx, src, body, stream, clientModel, keys, allowModelSwitch, retryDeadline, &lastFail); r != nil {
		a.SourceCooldownClear(intOf(src, "id"))
		r.Client = client
		r.RecvAt = recvAt
		return r
	}

	// ② 多备源遍历
	if r := a.tryBackups(ctx, src, body, stream, clientModel, client, tierHint, &lastFail); r != nil {
		r.Client = client
		r.RecvAt = recvAt
		return r
	}

	// 全部失败
	final := lastFail
	if final == nil {
		final = &AttemptResult{Error: "上游请求失败（无可用密钥）"}
	}
	// 失败也要带上是哪把 key 挂的：之前恒为 nil，日志里
	// source_key_id / source_key_note 全空，无法定位故障密钥。
	return &FailoverResult{
		RecvAt:    recvAt,
		Client:    client,
		Result:    final,
		Source:    src,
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
	lastFail **AttemptResult,
) *FailoverResult {
	*lastFail = nil // 失败结果只反映本源，避免沿用上一个源的错误去标记冷却

	r := a.trySourceKeys(ctx, src, keys, body, stream, lastFail, retryDeadline)
	if r != nil {
		return r
	}

	// 同源换模型：仅 auto 模式
	if allowModelSwitch {
		for _, alt := range sourceOtherModels(src, clientModel) {
			altBody := copyMap(body)
			altBody["model"] = SourceMapModel(src, alt)
			r := a.trySourceKeys(ctx, src, keys, altBody, stream, lastFail, retryDeadline)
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
	lastFail **AttemptResult,
) *FailoverResult {
	tried := []int{intOf(src, "id")}
	max := a.FailoverMaxSources()

	for len(tried) <= max {
		cands := a.SourceCandidates(clientModel, tried, SelectCtx{
			KeyType: client.KeyType, UserID: client.UserID, TierMask: &client.TierMask,
		})
		if len(cands) == 0 {
			break
		}
		next := cands[0]
		tried = append(tried, intOf(next, "id"))

		backupBody := copyMap(body)
		backupBody["model"] = SourceMapModel(next, clientModel)
		keys := a.SourceKeysEnabled(intOf(next, "id"))

		// 备源不等待（retryDeadline 零值）
		r := a.trySource(ctx, next, backupBody, stream, clientModel, keys, false, time.Time{}, lastFail)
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
		var passFail *AttemptResult
		var roundCodes []int
		netFail := 0

		// 随机起始顺序（负载均摊，避免第一个 Key 先被打爆）
		shuffled := make([]map[string]any, len(keys))
		copy(shuffled, keys)
		if len(shuffled) > 1 {
			shuffleMaps(shuffled)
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
			keyPlain := a.KeyDecrypt(strOf(sk, "key_value"))
			if keyPlain == "" {
				continue
			}

			tried++
			at := a.attempt(ctx, src, sk, keyPlain, body, stream)

			// 上游 400 且错误像参数问题：清洗消息后重试一次
			if !at.OK && at.HTTP == 400 && upstreamInvalidParam(string(at.Body)) {
				cleanBody := sanitizeChatMessages(body)
				if cleanBody != nil {
					if retry := a.attempt(ctx, src, sk, keyPlain, cleanBody, stream); retry.OK || retry.HTTP != 400 {
						at = retry
					}
				}
			}

			if at.OK {
				a.KeyCooldownClear(keyID)
				return &FailoverResult{Result: at, Source: src, SourceKey: sk}
			}

			// 限流码：该 key 在下一分钟窗口前不再尝试
			if RateLimitCodes(src)[at.HTTP] {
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
			if skipCooling > 0 {
				ids := make([]int, 0, len(keys))
				for _, k := range keys {
					ids = append(ids, intOf(k, "id"))
				}
				if rem := a.KeyCooldownMinRemaining(ids); rem > 0 {
					passFail.RetryAfter = rem
				}
			}

			// 全部 key 都在冷却：**直接返回，不在请求内挂起等待**。
			//
			// 为什么改掉旧的「精确等待最早恢复的 key」：高并发下（实测 20 并发）
			// 请求是同时涌入的，冷却尚未建立时全部进入这里，然后每个请求各自
			// 等 22 秒、重试、发现仍在冷却、再等，累积到 54 秒才失败。
			// 而客户端拿到 Retry-After 自行退避，比在服务端挂起体验好得多——
			// 挂起期间还占着连接与 goroutine（PHP 侧是占 FPM worker，问题更大）。
			//
			// 例外：wait-no-source（完全没有其他源可接）时仍保留等待，
			// 因为那种场景下快速失败等于让客户端直接看到错误。

			// 全部积分用完：不是限流，等也不会恢复
			if skipNoCredit > 0 && skipCooling == 0 && skipDegraded == 0 {
				passFail.Error = "该渠道账号积分已全部用完，暂不请求（签到或充值拿到积分后自动恢复）"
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
			if skipNoCredit > 0 {
				why = append(why, "账号积分已用完")
			}
			passFail.Error = "源内密钥均暂不可用（" + strings.Join(why, " + ") + "），约 " +
				itoa(passFail.RetryAfter) + " 秒后自动重试"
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
			}
		}

		// 限流挂起重试：本轮尝试过的每个密钥都返回限流码
		allRateLimited := tried > 0 && len(roundCodes) == tried
		if allRateLimited {
			limitSet := RateLimitCodes(src)
			for _, code := range roundCodes {
				if !limitSet[code] {
					allRateLimited = false
					break
				}
			}
		}
		if allRateLimited && !retryDeadline.IsZero() {
			remaining := int(time.Until(retryDeadline).Seconds())
			if remaining > 0 {
				retryRound++
				ids := make([]int, 0, len(keys))
				for _, k := range keys {
					ids = append(ids, intOf(k, "id"))
				}
				wait := a.KeyCooldownMinRemaining(ids)
				if wait < 1 && passFail != nil {
					wait = passFail.RetryAfter
				}
				if wait < 1 {
					if retryRound == 1 {
						wait = SourceKeyRetryFirstWait
					} else {
						wait = SourceKeyRetryProbeWait
					}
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

// attempt 单次上游请求
func (a *App) attempt(ctx context.Context, src map[string]any, sk map[string]any, keyPlain string, body map[string]any, stream bool) *AttemptResult {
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
	case fail.HTTP == 401 || fail.HTTP == 403:
		a.SourceCooldownMark(srcID, sourceCooldownAuthSeconds, "凭据失效")
	case fail.HTTP >= 500:
		sec := a.SourceCooldownSeconds(srcID, 0)
		a.SourceCooldownMark(srcID, sec, "上游故障")
	case RateLimitCodes(src)[fail.HTTP]:
		// 限流冷却固定 ≤60 秒，**不走 60/300/900 退避阶梯**。
		// 原因（PHP 侧实测结论）：限流 1~2 分钟即恢复；密钥级冷却已精确到「下一分钟窗口」，
		// 源级只需短冷却即可。走阶梯会让同一源连续几次限流后被锁死 5~15 分钟，
		// 而本项目常见「一个模型只有 1 个源」的部署形态，锁源等于整个模型不可用。
		sec := fail.RetryAfter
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
