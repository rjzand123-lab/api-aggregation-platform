// 失败收尾时补记「上游额度耗尽」冷却（2026-12-10）。
//
// ## 为什么需要这一层
//
// classifyFailure 只在**发请求那一刻**拿到 HTTP 状态码与响应体。但有一类上游
// 把额度耗尽放在 **HTTP 200 + 流内错误帧**里：
//
//	request_logs 106599 / 106611 / 106612（2026-12-10 11:28–11:29）
//	status_code=502（对外），error_message="Your requests have exceeded the quota."
//
// 此时 failover 层看到的是 200，判成功并提交会话绑定；真正的内容错误要等
// 流式管道读完后才由 httpsrv 发现（见 httpsrv/streamfail.go）。于是：
//
//	· 该账号从未被 QuotaCooldownMark 冷却 → 下一轮仍会被选中
//	· 会话绑定又固定在它上面 → 同一段对话连续撞同一把已空账号
//
// 用户侧表现就是「桌面端一直报额度用尽，别的客户端却正常」。
//
// ## 判据复用，不新造一套
//
// 文本判定直接复用 quotaBodyMatch + QuotaKeywords（与 402/429 路径同一份关键词），
// 这样以后补关键词只需改 quota.go 一处。
package app

import "log"

// QuotaCooldownFromFailure 按失败文本补记额度耗尽冷却
//
// 返回冷却秒数（0 = 这段文本不是额度耗尽，未做任何事）。
//
// 只给**已确定失败**的收尾路径调用（流内错误帧 / 业务错误信封）：
// 成功响应里也可能出现 "quota" 字样（用户问「quota 是什么意思」），
// 在成功路径上调用会把正常账号冤枉地锁一整天。
func (a *App) QuotaCooldownFromFailure(src, sk map[string]any, text string) int {
	if a == nil || sk == nil || text == "" {
		return 0
	}
	if !quotaBodyMatch(QuotaKeywords(src), []byte(text)) {
		return 0
	}
	keyID := intOf(sk, "id")
	if keyID <= 0 {
		return 0
	}
	// 反代账号：实时查积分，还有余额说明不是真耗尽，不锁账号（2026-12-19）。
	if a.RelayCreditsStillAvailable(src, sk) {
		return 0
	}
	// 已经在冷却：不重复写库/写日志（流式失败可能被同一条流触发多次）
	if a.QuotaCooldownActive(keyID) {
		return a.QuotaCooldownRemaining(keyID)
	}
	sec := a.QuotaCooldownMark(src, keyID)
	log.Printf("额度耗尽(失败文本)：key=%d src=%d 冷却 %ds（上游未给额度状态码，按响应文案判定）",
		keyID, intOf(src, "id"), sec)
	return sec
}
