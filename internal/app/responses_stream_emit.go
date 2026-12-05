// Responses 转换器的 SSE 帧输出与响应对象构造（从 responses_stream.go 拆出）
//
// 拆分理由（2026-12-05）：补齐工具调用与修正 output_index 编号后
// responses_stream.go 涨到 232 行，逼近 240 死线。这里放的是「怎么把事件
// 写成 SSE 帧」「completed 里的 response 对象长什么样」，与转换器的状态机
// 是两件事，按职责拆开。
package app

import (
	"strings"
	"time"
)

// ---------------------------------------------------------------- 内部

// emit 输出一条 event+data 双行 SSE 帧
func responsesEmit(out *strings.Builder, event string, data map[string]any) {
	out.WriteString("event: " + event + "\n")
	out.WriteString("data: " + mustJSONLine(data) + "\n\n")
}

// responsesParseData 从一帧原始文本里取 data 行的内容
func responsesParseData(raw string) string {
	for _, line := range strings.Split(raw, "\n") {
		if strings.HasPrefix(line, "data:") {
			return strings.TrimSpace(line[5:])
		}
	}
	return ""
}

// responsesResponseObj 构造 responses 响应对象
//
// model 固定空串：PHP 的 responses_response_obj() 不填 model，
// 客户端以 output 内容为准。保持一致避免契约漂移。
func responsesResponseObj(id, status string, output []any) map[string]any {
	if output == nil {
		output = []any{}
	}
	return map[string]any{
		"id":         id,
		"object":     "response",
		"created_at": time.Now().Unix(),
		"status":     status,
		"model":      "",
		"output":     output,
	}
}
