// 非流式响应体的质量元数据补采（finish_reason / 工具调用个数）。
//
// 从 response_state.go 拆出（原文件 214 行）。拆分依据：response_state.go 回答
// 「这次响应算成功还是哪类失败」（写 request_logs.response_state），本文件回答
// 「成功时这次调用了几个工具、怎么结束的」（写质量统计）——判定对象与落库列都不同。
package app

import (
	"encoding/json"
)

// ResponseCaptureMeta 从非流式响应体里补采 finish_reason 与工具调用个数
//
// 流式在 scanChatFrames 里采。解析失败不抛异常：
// 这只是诊断，不能让日志逻辑影响响应。
func (a *App) ResponseCaptureMeta(q *QualityBag, chatBodyJSON string) {
	if !a.QualityLogEnabled() || chatBodyJSON == "" {
		return
	}
	var j map[string]any
	if json.Unmarshal([]byte(chatBodyJSON), &j) != nil {
		return
	}
	ch := firstChoice(j)
	if ch == nil {
		return
	}
	if fr, ok := ch["finish_reason"].(string); ok {
		q.Finish(fr)
	}
	if msg, ok := ch["message"].(map[string]any); ok {
		if tcs, ok := msg["tool_calls"].([]any); ok {
			q.ToolCalls(len(tcs))
		}
	}
}
