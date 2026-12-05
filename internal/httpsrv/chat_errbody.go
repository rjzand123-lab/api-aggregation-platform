// 上游错误体的解析与文本截断（从 chat_part2.go 拆出，原文件超 240 行死线）。
//
// 拆分理由：chat_part2.go 的职责是「写日志 + 扣费」，而本文件是**纯解析**——
// 给定一段上游响应体，抽出人能读的那句话。两者没有共享状态，
// 混在一起时改一个错误文案格式要在计费代码里翻半天。
//
// 关联：chat_part2.go 的 logFailure（调用 upstreamRawError）、
// app/payload.go（错误体落盘）。
package httpsrv

import (
	"encoding/json"
	"strings"
)

// upstreamRawError 从上游错误体里抽出「人可读的真实报错」，给调试模式用。
//
// 上游错误体形状各异，按优先级依次尝试：
//
//	{"error":{"message":"..."}}           OpenAI / 多数中转
//	{"detail":{"error":{"message":"…"}}}  本项目的 AMD 源（实测格式，两层嵌套）
//	{"detail":{"message":"…"}}            FastAPI 风格
//	{"error":"..."}                       简易信封
//	{"message":"..."} / {"msg":"..."}     部分国内上游
//
// 都取不到就整段返回（截断到 300 字），绝不再用关键词猜测代替真实原因。
func upstreamRawError(body []byte) string {
	s := strings.TrimSpace(string(body))
	if s == "" {
		return ""
	}
	var doc map[string]any
	if json.Unmarshal(body, &doc) == nil {
		if msg := digErrorText(doc, 0); msg != "" {
			return truncRunes(msg, 300)
		}
	}
	return truncRunes(s, 300)
}

// digErrorText 递归在错误信封里找可读文案（最多下探 3 层，防御异常深嵌）
func digErrorText(m map[string]any, depth int) string {
	if depth > 3 {
		return ""
	}
	// 先看本层的常见字段
	for _, k := range []string{"message", "msg", "detail", "reason", "error_message"} {
		v, ok := m[k]
		if !ok || v == nil {
			continue
		}
		switch t := v.(type) {
		case string:
			if strings.TrimSpace(t) != "" {
				return t
			}
		case map[string]any:
			// detail:{error:{message}} 或 detail:{message}
			if inner := digErrorText(t, depth+1); inner != "" {
				return inner
			}
		}
	}
	// error 字段单独处理（可能是对象或字符串）
	if v, ok := m["error"]; ok && v != nil {
		switch t := v.(type) {
		case string:
			if strings.TrimSpace(t) != "" {
				return t
			}
		case map[string]any:
			if inner := digErrorText(t, depth+1); inner != "" {
				return inner
			}
		}
	}
	return ""
}

// truncRunes 按字符截断（不切坏多字节）
func truncRunes(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "…"
}
