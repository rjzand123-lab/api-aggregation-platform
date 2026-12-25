// 一轮密钥遍历结束后的收尾：失败文案、Retry-After 计算、挂起重试判定。
//
// 从 failover_part4.go 的 trySourceKeys 抽出（原函数 591 行，超 50 行硬上限）。
// 这里的文案规则是「日志详细、对外脱敏」的分界线，改错会泄露渠道结构。
package app

import (
	"context"
	"log"
	"strings"
	"time"
)

// finishRoundNoTried 本轮没有任何密钥真正发出请求（全部在冷却中）的收尾
// 详细决策记录已移入知识库与提交说明。
func (a *App) finishRoundNoTried(src map[string]any, keys []map[string]any, clientModel string,
	st keySkipState, passFail *AttemptResult, lastFail **AttemptResult) bool {

	if passFail == nil {
		return false
	}
	passFail.RetryAfter = a.noKeyRetryAfter(keys, st)

	// 全部 key 都不可用时的终态判定。
	// 详细决策记录已移入知识库与提交说明。

	if a.allNoCreditOrQuota(src, clientModel, st, passFail, lastFail) {
		return true
	}

	// 先把失败文案填好：等待超时后原样返回，不重新组装（两处口径一致）。
	a.fillNoKeyFailMessage(keys, clientModel, st, passFail, lastFail)

	// 只有「分钟级限流冷却」与「独占占用」值得等：两者都在 60 秒内自动恢复。
	// 其它跳过原因（连续失败降级等）没有明确的恢复时刻，等也等不到。
	return !(st.skipCooling > 0 || st.skipBusy > 0)
}

// fillNoKeyFailMessage 填充「源内密钥均不可用」的失败文案
//
// 等待路径与终态路径共用同一段文案，避免两处口径漂移。
func (a *App) fillNoKeyFailMessage(keys []map[string]any, clientModel string,
	st keySkipState, passFail *AttemptResult, lastFail **AttemptResult) {

	if passFail == nil {
		return
	}
	why := skipReasons(st)
	// 全部不可用时统一回 429：客户端（含 SDK）按 429 会退避重试，
	// 按 503 则会认为「服务挂了」直接报错给用户。
	passFail.HTTP = 429
	passFail.Error = "源内密钥均暂不可用（" + strings.Join(why, " + ") + "），约 " +
		Itoa(passFail.RetryAfter) + " 秒后自动重试"
	// 对外文案：只说要等多久，不提「密钥/积分/降级」这些内部状态
	passFail.ClientMessage = modelTxtFor(clientModel) +
		"请求过于频繁，请约 " + Itoa(maxInt(1, passFail.RetryAfter)) + " 秒后重试"
	*lastFail = passFail
}

// buildRoundFailMessage 汇总本轮失败文案（详细给日志，脱敏给客户端）
func (a *App) buildRoundFailMessage(src, body map[string]any, keys []map[string]any,
	clientModel string, stream bool, tried int, st keySkipState, passFail *AttemptResult) {

	who, note := lastTriedKey(keys, passFail)
	skipTxt := ""
	if st.skipCnt > 0 {
		skipTxt = "，" + Itoa(st.skipCnt) + " 个已降级跳过"
	}
	hint := UpstreamFailHint(string(passFail.Body))
	detail := ""
	if hint != "" {
		detail = "（" + hint + "）"
	}
	// 源名 + 实际发给上游的模型名：用户报障时最常问的就是
	// 「到底调的是哪个模型、走的哪个源」，这些必须直接可读。
	where := failWhere(src, body)
	// passFail.Error 在「上游返回了 HTTP 错误但没有网络错误」时是空串
	// （attempt 只在 res.Err != nil 时才填 Error）。这种情况直接展示
	// 上游 HTTP 状态码，不要留一个空的消息再接括号提示。
	reason := strings.TrimSpace(passFail.Error)
	if reason == "" {
		if passFail.HTTP > 0 {
			reason = "上游返回 HTTP " + Itoa(passFail.HTTP)
		} else {
			reason = "上游请求失败"
		}
	}
	passFail.Error = "源内 " + Itoa(tried) + " 个密钥均失败" + skipTxt +
		"，最后尝试 " + who + "（" + note + "）：" + where + reason + detail

	// 对外文案：**不暴露**源名/源id/密钥id/上游真实模型名。
	//
	// where 里的模型名是 body["model"]，即已按源映射过的**真实上游名**
	// （如 nex-n2.6-2026-11-05）。而用户请求的是别名（如 deepseek-flash），
	// 把上游真名回给他等于泄露渠道结构。这里统一用 clientModel。
	passFail.ClientMessage = a.publicFailMessage(passFail, clientModel, stream)
}

// roundRetryWait 计算本轮失败后的挂起等待时长
//
// 等待时长优先级：密钥冷却剩余 → 上游给的 Retry-After → 固定探测间隔。
func (a *App) roundRetryWait(keys []map[string]any, passFail *AttemptResult, retryRound int) int {
	ids := make([]int, 0, len(keys))
	for _, k := range keys {
		ids = append(ids, intOf(k, "id"))
	}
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
	return wait
}

// noKeyRetryAfter 计算「全部密钥不可用」时的 Retry-After
//
// Retry-After 用「最早恢复的 key 还剩多少秒」而不是笼统的「到下一分钟」：
// 后者上限 60 秒，可能让客户端多等近一倍时间。
func (a *App) noKeyRetryAfter(keys []map[string]any, st keySkipState) int {
	retryAfter := keyCdSecondsToNextMinute()
	// 只因「独占占用」而不可用：等 1-3 秒就有机会，不必让客户端等满一分钟
	if st.skipBusy > 0 && st.skipCooling == 0 && st.quotaHits == 0 {
		retryAfter = 2
	}
	if st.skipCooling > 0 {
		ids := make([]int, 0, len(keys))
		for _, k := range keys {
			ids = append(ids, intOf(k, "id"))
		}
		if rem := a.KeyCooldownMinRemaining(ids); rem > 0 {
			retryAfter = rem
		}
	}
	return retryAfter
}

// skipReasons 把跳过统计翻成人可读的原因列表
func skipReasons(st keySkipState) []string {
	why := []string{}
	if st.skipDegraded > 0 {
		why = append(why, "连续失败已临时降级")
	}
	if st.skipCooling > 0 {
		why = append(why, "限流冷却")
	}
	if st.quotaHits > 0 {
		why = append(why, "今日额度已用完")
	}
	if st.skipNoCredit > 0 {
		why = append(why, "账号积分已用完")
	}
	if st.skipBusy > 0 {
		why = append(why, "账号正在处理其它请求")
	}
	return why
}

// failWhere 拼接失败文案里的「源 + 模型」定位串（仅用于日志）
func failWhere(src, body map[string]any) string {
	where := ""
	if name := strings.TrimSpace(strOf(src, "name")); name != "" {
		where = "源「" + name + "」"
		if sid := intOf(src, "id"); sid > 0 {
			where += "#" + Itoa(sid)
		}
		where += " "
	}
	if m := strings.TrimSpace(strOf(body, "model")); m != "" {
		where += "模型 " + m + "："
	}
	return where
}

// ---- 合并自 failover_round_part2.go ----

// 本文件由 failover_round.go 按职责拆分而来（原文件超 200 行硬上限）。

// allNoCreditOrQuota 处理「积分全用完」与「额度全耗尽」两个不可等待的终态
//
// 两者都不是限流：等下去不会恢复，所以必须给出「明天再来 / 联系管理员」
// 这类准确文案，而不是笼统的「稍后重试」。
func (a *App) allNoCreditOrQuota(src map[string]any, clientModel string, st keySkipState,
	passFail *AttemptResult, lastFail **AttemptResult) bool {

	// 全部积分用完：不是限流，等也不会恢复。
	// 详细决策记录已移入知识库与提交说明。
	allNoCredit := st.candTotal > 0 && st.skipNoCredit >= st.candTotal
	allQuota := st.candTotal > 0 && st.quotaHits >= st.candTotal
	if allNoCredit && st.skipCooling == 0 && st.skipDegraded == 0 {
		passFail.Error = "该渠道账号积分已全部用完，暂不请求（签到或充值拿到积分后自动恢复）"
		passFail.ClientMessage = modelTxtFor(clientModel) +
			"服务暂时不可用，请稍后重试或联系管理员"
		*lastFail = passFail
		return true
	}
	// 全部额度耗尽：等到刷新时刻才恢复，可能是几小时，不能报「稍后重试」误导
	if allQuota && st.skipCooling == 0 && st.skipDegraded == 0 {
		passFail.HTTP = 429
		passFail.QuotaExhausted = true
		passFail.Error = "源内账号今日额度均已用完，等待上游额度刷新（源「" +
			strOf(src, "name") + "」#" + Itoa(intOf(src, "id")) + "，刷新整点 " +
			Itoa(QuotaResetHour(src)) + ":00）"
		passFail.ClientMessage = modelTxtFor(clientModel) +
			"今日额度已用完，请稍后重试或明天再来"
		*lastFail = passFail
		return true
	}
	return false
}

// lastTriedKey 找出「最后真正尝试的那把 key」的展示串
//
// 必须是「最后真正尝试的那把 key」，不能取 keys[0]：
// 密钥是随机起始顺序试的，取列表第一个会报错报成一把
// 根本没被尝试的 key，排查时直接找错对象。
func lastTriedKey(keys []map[string]any, passFail *AttemptResult) (string, string) {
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
		who = "key#" + Itoa(intOf(last, "id"))
		note = strings.TrimSpace(strOf(last, "note"))
	}
	return who, note
}

// shouldRetryRound 判定本轮失败后是否应挂起重试（2026-11-23 按需求放宽）
// 详细决策记录已移入知识库与提交说明。
func shouldRetryRound(tried int, roundCodes []int, retryDeadline time.Time) bool {
	if tried <= 0 || retryDeadline.IsZero() {
		return false
	}
	for _, code := range roundCodes {
		if isClientFaultCode(code) {
			return false
		}
	}
	return true
}

// logQuotaOrRateLimit 记录日级限流的冷却决策（供排查「为什么这个账号被锁了」）
func logQuotaOrRateLimit(kind string, keyID, srcID, sec, retryAfter int) {
	log.Printf("%s：key=%d src=%d 冷却 %ds（Retry-After=%ds），不再按 60 秒循环重打",
		kind, keyID, srcID, sec, retryAfter)
}

// tryLegacyAPIKey 无密钥时回退到老库 api_key 字段（单次，不重试）
func (a *App) tryLegacyAPIKey(ctx context.Context, src, body map[string]any, stream bool, lastFail **AttemptResult) *FailoverResult {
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
