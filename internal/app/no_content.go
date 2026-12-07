// 「上游 2xx 但什么都没给」的判定与标记（AttemptResult.NoContent）。
//
// ## 为什么单独成文件
//
// 这个字段在 failover_attempt.go 的 finalOutcome 与 failover_part3.go 里
// 被当成「不算成功、继续换号/换源」的判据，但**全仓从未赋值**（审查 06 🟡3）：
//
//	$ grep -rn 'at.NoContent =' internal/  → 改造前零命中
//
// 于是上游 2xx 回空流时 finalOutcome 的 !at.NoContent 恒真 → 判成成功短路，
// 不换密钥、不换源、不冷却，客户端收到空回复，而 streamfail.go 那套
// 「空流必须判失败」的设计只对 ErrMsg/Err 生效，对真正的空流不生效。
//
// 现在把判定收敛到这一个函数：**非流式**的 2xx + 0 字节响应体在这里置 true
// （响应体此时已整段读进内存，判定是确定的）；**流式**的空流要等读完才知道，
// 因此由 httpsrv 侧的 streamNoContent（internal/httpsrv/streamfail.go）
// 在流结束后置 true 并走失败收尾。
package app

import "bytes"

// markEmptyNonStreamBody 非流式 2xx 但响应体为 0 字节 → 标记 NoContent
//
// 只认 HTTP 200：204/205 这类「本来就不带正文」的状态码不在此列，
// 它们不是 chat completion 的合法形态，交给既有的「非 JSON 原样透传」处理。
//
// 置 true 之后 tryOneKey 不再认它作成功，于是既有的
// classifyFailure → finalOutcome（!at.NoContent）→ 换下一把密钥 →
// tryBackups 换源 这条链路会真正生效。
func markEmptyNonStreamBody(at *AttemptResult, stream bool) {
	if at == nil || !at.OK || stream || at.StreamBody != nil || at.HTTP != 200 {
		return
	}
	if len(bytes.TrimSpace(at.Body)) != 0 {
		return
	}
	at.NoContent = true
	// 日志与对外文案都要有可读原因：改造前这条路径落的是
	// 「上游返回 HTTP 200」，管理员完全看不出发生了什么。
	at.Error = "上游返回 HTTP 200 但响应体为空（0 字节）"
}
