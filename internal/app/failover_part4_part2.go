// 本文件由 failover_part4.go 按职责拆分而来（原文件超 200 行硬上限）。
package app

// settleRound 一轮结束后的收尾处理
//
// 返回 true 表示已产出终态（调用方应 return nil）。
func (a *App) settleRound(src, body map[string]any, keys []map[string]any, clientModel string,
	stream bool, tried int, st keySkipState, passFail *AttemptResult, lastFail **AttemptResult) bool {

	// 本轮没有任何密钥真正发出请求（全部在冷却中）
	//
	// finishRoundNoTried 返回 true 表示「不可等待的终态」（额度耗尽/积分用完），
	// 返回 false 表示「可等待」——此时 passFail 已填好文案与 Retry-After，
	// 由 trySourceKeys 决定是否挂起（见 failover_nokey_wait.go）。
	if tried == 0 && st.skipCnt > 0 && passFail != nil {
		return a.finishRoundNoTried(src, keys, clientModel, st, passFail, lastFail)
	}
	// 汇总本轮结果
	if passFail != nil {
		*lastFail = passFail
		if tried > 0 {
			a.buildRoundFailMessage(src, body, keys, clientModel, stream, tried, st, passFail)
		}
	}
	return false
}

// dispatchOutcome 按单密钥尝试的分类更新本轮状态
//
// 返回 (done, stop, passFail)：
//   - done 非空 → 本轮定局，立即返回它
//   - stop=true → 停止本轮剩余密钥（连续无响应）
//   - 否则继续下一把
func (a *App) dispatchOutcome(src, sk map[string]any, at *AttemptResult, outcome keyAttemptOutcome,
	passFail *AttemptResult, st *keySkipState, roundCodes *[]int, netFail *int) (*FailoverResult, bool, *AttemptResult) {

	switch outcome {
	case outcomeOK, outcomeClientFault, outcomeStreamOK:
		return &FailoverResult{Result: at, Source: src, SourceKey: sk}, false, passFail
	case outcomeQuota, outcomeRateLimited:
		passFail = at
		passFail.QuotaExhausted = true
		passFail.LastKey = sk
		passFail.LastSource = src
		*roundCodes = append(*roundCodes, at.HTTP)
		st.quotaHits++
		return nil, false, passFail
	case outcomeSourceReject:
		// 本源按内容/渠道策略拒绝了这条请求：同源换号必然同样被拒（判据是内容
		// 而不是账号），所以停掉本源剩余密钥、把失败交给外层换源。
		//
		// **不给密钥冷却**：账号本身没问题，冷却它等于冤枉一个干净账号。
		passFail = at
		passFail.LastKey = sk
		passFail.LastSource = src
		*roundCodes = append(*roundCodes, at.HTTP)
		return nil, true, passFail
	}

	passFail = at
	// 记住最后一次真正发出请求的密钥：失败落日志时要写进
	// request_logs.source_key_id / source_key_note，否则排查时
	// 只知道「源内 N 个密钥均失败」，不知道是哪把 key。
	passFail.LastKey = sk
	// 同时记住「最后失败在哪个源」：failover 可能已换到备源，
	// 而落库用的 Source 是初始选源，不记这个就会张冠李戴（见字段注释）。
	passFail.LastSource = src
	*roundCodes = append(*roundCodes, at.HTTP)

	// 连续 2 个 key 无 HTTP 响应：整条源可能有问题，停止本轮
	if at.HTTP == 0 {
		*netFail++
	} else {
		*netFail = 0
	}
	if *netFail >= 2 {
		passFail.Error += "（连续 2 个密钥均无响应，已停止重试本源的其余密钥）"
		return nil, true, passFail
	}
	return nil, false, passFail
}

// record 累加一次跳过统计（why 取值见 keySkippable）
func (s *keySkipState) record(why string) {
	s.skipCnt++
	switch why {
	case "degraded":
		s.skipDegraded++
	case "cooling":
		s.skipCooling++
	case "quota":
		s.quotaHits++
	case "ncredit":
		// 积分用完与额度耗尽同属「等到某个时刻才恢复」的长冷却：
		// 都记进 quotaHits，让挂起重试逻辑别白等 55 秒（见 suspendAndRetry）。
		s.skipNoCredit++
		s.quotaHits++
	}
}
