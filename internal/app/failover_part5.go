// 单次上游请求的发送与结果组装（故障切换数据面的最热路径）。
//
// 从 failover_part5.go 拆出（该文件原 201 行）。拆分依据：本文件只负责「把一次请求
// 真的发出去并把结果整理成 AttemptResult」；失败后的源级冷却策略（冷却多久、锁不锁整源）
// 在 failover_cooldown.go——「怎么发」与「坏了怎么罚」是两套独立的判定。
package app

import (
	"context"
	"time"

	"aiapigo/internal/risk"
)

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
	// WorkBuddy 等渠道需要 key id 才能把刷新后的 token 回写到对应 source_keys 行
	if sk != nil {
		src = copyMap(src)
		src["_key_id"] = intOf(sk, "id")
	}
	up, err := a.BuildRequest(src, keyPlain, body, stream)
	if err != nil {
		return &AttemptResult{Error: err.Error()}
	}
	// 协议构建后再检查一次，直接看**最终序列化字节**：字段转换、工具调用
	// 注入与私有协议编码都发生在这里，只看 body map 会漏掉真正发出去的内容。
	// 本地拦截不计源请求速率、不增加上游尝试次数，也绝不进入 ForwardOnceCtx。
	if verdict := a.RiskAssess(ctx, src, sk, body, up.Payload, strOf(src, "protocol")); verdict != nil &&
		verdict.Action == risk.ActionBlock {
		return &AttemptResult{OK: false, HTTP: 451, RiskBlocked: true, RiskVerdict: verdict, RiskBody: body,
			UpstreamCodeNorm: "content_blocked", ClientMessage: ModerationBlockMessageFor(RiskScopeFromContext(ctx).AutoBan),
			Error: "本地最终请求内容判定拦截，未发送上游"}
	}
	a.RateHitSource(intOf(src, "id"))
	// 尝试计数（2026-11-30 修复 P0-4）：必须在真正发出请求前累加。
	//
	// 放在 BuildRequest 之后：构建失败不算一次上游尝试（请求根本没出去）。
	// 放在 ForwardOnceCtx 之前：与「实际发出的上游请求数」严格一一对应，
	// 含换密钥、换源、400 降级重试——这正是 attempt_count 的语义。
	//
	// 改造前 QualityBag.Attempt()（已于 2026-12-07 删除）定义后从未被调用，生产 2306 条记录
	// attempt_count 全为 0（见 attempt_counter.go 注释）。
	attemptCount(ctx)
	sentAt := time.Now()
	// 占位日志行补「真正发出上游」的时刻（见 logging_pending.go）：
	// 放在这里而不是调用方，是因为切源重试会多次走到这里，最终一次才是
	// 「真正的发送时间」；调用方拿不到每次尝试的时刻。
	a.MarkLogSent(PendingLogIDFrom(ctx), sentAt)
	res := a.ForwardOnceCtx(ctx, src, up, stream)
	// WorkBuddy 401/403 兜底刷新（2026-12-04）：
	// WorkBuddyNeedsRefresh 依赖 expiresAtMs，旧凭据可能没有这个字段，
	// 401 时不会主动刷新，只会把账号冷却 60 秒。这里在真正拿到 401/403
	// 后先用 refreshToken 换新 token，再重试一次；刷新失败才走冷却。
	if (res.HTTP == 401 || res.HTTP == 403) && strOf(src, "protocol") == "workbuddy" {
		if fresh := a.workbuddyRetryCredential(src, keyPlain); fresh != "" {
			if up2, err2 := a.BuildRequest(src, fresh, body, stream); err2 == nil {
				if verdict := a.RiskAssess(ctx, src, sk, body, up2.Payload, strOf(src, "protocol")); verdict != nil &&
					verdict.Action == risk.ActionBlock {
					return &AttemptResult{OK: false, HTTP: 451, RiskBlocked: true, RiskVerdict: verdict, RiskBody: body,
						UpstreamCodeNorm: "content_blocked", ClientMessage: ModerationBlockMessageFor(RiskScopeFromContext(ctx).AutoBan),
						Error: "刷新凭据重试前的本地内容判定拦截，未发送上游"}
				}
				keyPlain = fresh
				up = up2
				attemptCount(ctx)
				sentAt = time.Now()
				a.MarkLogSent(PendingLogIDFrom(ctx), sentAt)
				res = a.ForwardOnceCtx(ctx, src, up2, stream)
			}
		}
	}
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
		// 只有「还没拿到 HTTP 响应」的超时允许追加一轮换号。
		// 响应体读取中途出错时 res.HTTP 已非 0，且可能已经输出内容，绝不能重发。
		at.NoResponseTimeout = res.HTTP == 0 && isNoResponseTimeout(res.Err)
	}
	// 上游业务码：只有失败时才解析（成功响应的 body 里也有 code 字段，
	// 但那是正常响应结构，解析它没有意义且会误判）。
	if !at.OK {
		at.UpstreamCode, at.UpstreamCodeNorm = UpstreamCodePair(res.Body)
	}
	if res.StreamBody != nil {
		at.StreamBody = res.StreamBody
		// 2xx 但流式尚未产出：由上层读取时再判定 no_content
		// （见 httpsrv 的 streamNoContent：流读完后才知道有没有内容）
	}
	// 非流式 2xx 但响应体 0 字节：置 NoContent，让换号/换源逻辑生效
	// （见 no_content.go 的文件头说明）。
	markEmptyNonStreamBody(at, stream)
	return at
}
