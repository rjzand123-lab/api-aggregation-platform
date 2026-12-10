// 失败收尾时把「上游额度耗尽」回写进账号冷却（2026-12-10）。
//
// ## 修的是什么
//
// 有一类上游把额度耗尽放在 **HTTP 200 + 流内错误帧**里，而不是 402/429：
//
//	request_logs 106599 / 106611 / 106612（2026-12-10 11:28–11:29）
//	客户端看到 502，上游原文 "Your requests have exceeded the quota."
//
// failover 层在发请求那一刻只看到 200，判成功；真正的内容错误要等流读完
// 才由本包发现（见 streamfail.go）。于是该账号从未被冷却，会话绑定又固定在
// 它上面 —— 同一段对话连续撞同一把已空账号，用户侧表现是「桌面端一直报
// 额度用尽，其它客户端却正常」。
//
// ## 为什么放在 httpsrv 而不是 failover 层
//
// 判据（这句话是不是额度耗尽）与后果（冷却哪个账号）都在 app 侧复用同一份
// 实现（app.QuotaCooldownFromFailure → QuotaKeywords），本文件只负责
// 「在这条失败收尾路径上调用它」，不新写第二份关键词表。
//
// ## 只给确定失败的路径调用
//
// 成功响应里也可能出现 "quota" 字样（用户问「quota 是什么意思」）。
// 在成功路径调用会把正常账号冤枉地锁一整天，因此只在「本次已判失败」处调用。
package httpsrv

import (
	"aiapigo/internal/app"
)

// markQuotaCooldownFromFailure 按失败文本给该账号补记额度冷却
//
// text 取上游原文（流内错误帧文案 / 错误信封正文）；res 或账号为空时安全返回。
func (s *Server) markQuotaCooldownFromFailure(res *app.FailoverResult, text string) {
	if s == nil || res == nil || res.SourceKey == nil || text == "" {
		return
	}
	s.App.QuotaCooldownFromFailure(res.Source, res.SourceKey, text)
}

// quotaFailureText 取「可以拿来判额度耗尽」的上游文本
//
// 只认两种来源，其余一律返回空串（宁可不判，也不冤枉健康账号）：
//
//	① at.Error —— failover 层写的诊断文案，失败路径才会有值
//	② 确认是错误信封的响应体（IsDefiniteErrorEnvelope）—— 上游用 200 回
//	   {"error":{...}} 的情形
//
// 刻意**不用** at.Body 原文：某些失败路径上它是上游正常响应体，
// 用户问「quota 是什么意思」就会让正文里出现 quota 字样。
func quotaFailureText(at *app.AttemptResult) string {
	if at == nil {
		return ""
	}
	text := at.Error
	if app.IsDefiniteErrorEnvelope(at.Body) {
		text += " " + string(at.Body)
	}
	return text
}
