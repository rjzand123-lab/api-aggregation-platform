// 错误响应成型规则：error.type 派生、SSE 错误帧、给调用方的下一步动作。
// 非 HTTP 错误统一出口；Retry-After 由调用方设置；关联 errcodes.go、httpjson.go。
package httpsrv

import (
	"aiapigo/internal/app"
	"bytes"
	"encoding/json"
	"net/http"
	"strings"
)

// marshalNoEscape JSON 序列化（不转义 HTML）
//
// 标准 json.Marshal 会把 < > & 转成 \u003c 这类转义，中文错误文案里
// 出现 <key> 这类占位符时，抓包与日志都会变得难读。
func marshalNoEscape(v any) (string, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return "", err
	}
	return strings.TrimRight(buf.String(), "\n"), nil
}

// writeClientError 写一条 OpenAI 兼容错误响应；typ 为空时按状态码派生。
// 与 clientAPIError 的区别仅此一条。唯一调用方是 chat_write.go 流式失败路径
// （那里可能给不出 error.type）；其余调用点直接调 clientAPIError 更直白。
func writeClientError(w http.ResponseWriter, code int, msg, typ string) {
	if typ == "" {
		typ = errorTypeForStatus(code)
	}
	clientAPIError(w, msg, code, typ)
}

// upstreamErrorEnvelope 上游失败信封（供流式管道在已开流后补发错误帧）
//
// 为什么流式不能改状态码：响应头（含 HTTP 状态码）在第一次 Write 时就已
// 发出，之后无法更改。因此流式路径的错误只能以「流内错误帧」表达——
// 客户端读到这一帧就知道本次生成失败了，而不是拿到半截内容当成完整回答。
func upstreamErrorEnvelope(msg, typ string, code int) map[string]any {
	if typ == "" {
		typ = errorTypeForStatus(code)
	}
	return map[string]any{
		"error": map[string]any{
			"message": msg,
			"type":    typ,
			"code":    app.Itoa(code),
		},
	}
}

// protocolErrorEnvelope Anthropic / Responses 协议的错误信封。
// 两协议事件比 OpenAI 多一层顶层 "type":"error"：
//   Anthropic event: error / {"type":"error","error":{"type":..,"message":..}}
//   Responses event: error / {"type":"error","error":{..}}
// 少这层 type 官方 SDK 会静默忽略。
func protocolErrorEnvelope(msg, typ string, code int) map[string]any {
	inner := upstreamErrorEnvelope(msg, typ, code)["error"]
	return map[string]any{
		"type":  "error",
		"error": inner,
	}
}

// streamErrorPayload 把错误信封序列化成一条 SSE data 行
//
// 不转义 HTML：错误文案里有中文与 <key> 这类占位符，转义成 \u003c 后
// 客户端看到的仍是同样的字符，但日志与抓包里极难辨认。
func streamErrorPayload(msg, typ string, code int) string {
	b, err := marshalNoEscape(upstreamErrorEnvelope(msg, typ, code))
	if err != nil {
		return ""
	}
	return b
}

// isClientFaultStatus 该状态码是否属于「客户端自己能修」的问题
//
// 用途：流式补错误帧时决定文案方向——4xx 参数错要让用户改请求，
// 5xx/429 则让他等。此前一律说「请稍后重试」，400 参数错也叫用户重试，
// 用户只会一直撞同一面墙。
func isClientFaultStatus(code int) bool {
	return code == 400 || code == 401 || code == 402 || code == 403 || code == 404 || code == 413
}

// streamErrorHint 流式错误帧里给调用方的「下一步做什么」
func streamErrorHint(code int) string {
	switch {
	case code == 429:
		return "请稍后重试（限流期间重试会持续失败，建议按 Retry-After 退避）"
	case code == 402:
		return "请充值后再试"
	case code == 403:
		return "请检查密钥权限或联系管理员"
	case code == 401:
		return "请检查 API 密钥是否有效"
	case code == 413:
		return "请缩短对话历史或减少附带内容"
	case isClientFaultStatus(code):
		return "请按提示调整请求参数后重试"
	case code >= 500:
		return "请稍后重试；若持续出现请联系管理员"
	}
	return "请稍后重试"
}

// streamErrorMessage 组装流式错误帧的完整文案（下一步指引）
//
// 上游原文不进调用方文案：它可能带源名/模型真名等内部信息，平台侧
// 已在失败日志里完整记录。调用方始终只看脱敏后的可操作指引。
func streamErrorMessage(reason string, code int) string {
	base := "本次生成未能完成：" + streamErrorHint(code)
	return base
}

// relayProbeUserMsg 探测/账号类接口的错误文案分档：
// 用户端（uid>0）只给固定脱敏文案；管理员（uid==0）保留上游原文以便排查。
func relayProbeUserMsg(ownerUID []int, msg string) string {
	if uidOf(ownerUID) > 0 {
		return "操作失败，请检查凭据或稍后重试"
	}
	return msg
}

// relayProbeUserResult 探测结果里可能夹带上游原文的字段（reason/warning）
// 对用户端统一替换为固定文案；管理员端原样返回。
func relayProbeUserResult(ownerUID []int, out map[string]any) map[string]any {
	if uidOf(ownerUID) == 0 {
		return out
	}
	for _, k := range []string{"reason", "warning"} {
		if v, ok := out[k].(string); ok && strings.TrimSpace(v) != "" {
			out[k] = "检测失败，请检查凭据或稍后重试"
		}
	}
	return out
}
