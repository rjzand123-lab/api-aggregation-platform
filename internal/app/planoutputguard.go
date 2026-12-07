// 输出防护的「留证」入口（2026-12-07）。
//
// ## 职责
//
// 扣减事务里只做判定与落状态（usergrant/grant_pause.go）；本文件负责
// **让这件事被人看见**：打一行可检索的日志，并为将来的「载荷留档」
// 留一个明确的挂点。
//
// ## 为什么载荷留档现在只留挂点（需求方原话）
//
// 「到时候会给它加上」——他要把那套落盘能力接进来，但接法（存多久、
// 存哪些、按包还是按用户）还没定。现在直接调用落盘会把「写盘策略」这个
// 未定的决定固化在代码里，将来改起来要动扣费链路。
//
// 所以这里只把**该留的证据要素**打全（批次、用户、密钥、模型、输出量、
// 额度、请求日志 id），任何后续方案都能凭这些要素回查或补存。
package app

import (
	"log"

	"aiapigo/internal/app/usergrant"
)

// noteOutputGuard 记录一次「输出越线」事件
//
// 参数 res 是刚完成扣减的结果：只处理**本次刚发生**的暂停/可疑
// （res.PausedBatches / res.SuspiciousBatches），不去查「当前有没有被暂停的包」——
// 后者每次请求都会命中，日志会被刷成噪声，真正的事件反而被埋掉。
func (a *App) noteOutputGuard(c *Client, userID int, res usergrant.ConsumeResult,
	model string, requestLogID int64, tokens Usage) {
	if len(res.PausedBatches) == 0 && len(res.SuspiciousBatches) == 0 {
		return
	}
	keyID := keyIDOf(c)
	for _, id := range res.PausedBatches {
		// 暂停是「用户会被立刻挡住」的事件，必须一眼可搜：前缀固定，
		// 带上全部可回查的要素（没有这些要素，事后只能凭时间猜是哪次调用）。
		log.Printf("[输出防护] 已暂停额度包 batch=%d user=%d key=%d model=%s "+
			"本次输出=%d 输入=%d 缓存命中=%d 请求日志=%d "+
			"原因=输出占本份额度超过 1%%（阈值 0.6%% 标可疑、1%% 暂停）",
			id, userID, keyID, model, tokens.Completion, tokens.Prompt, tokens.Cached, requestLogID)
	}
	for _, id := range res.SuspiciousBatches {
		if containsInt(res.PausedBatches, id) {
			// 同一批既可疑又暂停：上面那行信息更全，不重复打
			continue
		}
		log.Printf("[输出防护] 标记可疑额度包 batch=%d user=%d key=%d model=%s "+
			"本次输出=%d 请求日志=%d 原因=输出占本份额度超过 0.6%%（仍可继续使用）",
			id, userID, keyID, model, tokens.Completion, requestLogID)
	}
	// 载荷留档挂点：需求方计划后续接入「把这次请求的完整载荷落盘」。
	// 接入时应在此处按 requestLogID 定位 request_logs 那一行并落盘，
	// 不要在这里重新解析请求体（那时请求体早已释放）。
	a.markOutputGuardPending(userID, requestLogID)
}

// markOutputGuardPending 记录「这次请求需要留档」的待办（当前只写日志）
//
// 为什么单独一个函数而不是内联：将来接落盘时只改这一处，
// 调用方（noteOutputGuard）的判据与日志格式都不必动。
func (a *App) markOutputGuardPending(userID int, requestLogID int64) {
	if a == nil || requestLogID <= 0 {
		return
	}
	// 暂用普通日志而不是库表：留档策略（存多久、存哪些）未定，
	// 先建表会把未定的决定固化。日志已足够回答「哪次请求要留档」。
	log.Printf("[输出防护] 待留档 user=%d 请求日志=%d（载荷落盘尚未接入）", userID, requestLogID)
}

// containsInt 判断切片是否包含某值（本文件内小工具，避免引入额外依赖）
func containsInt(list []int, v int) bool {
	for _, x := range list {
		if x == v {
			return true
		}
	}
	return false
}
