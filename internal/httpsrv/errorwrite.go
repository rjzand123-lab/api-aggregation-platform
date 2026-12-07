// 错误响应的成型规则：error.type 派生、流内错误帧（SSE）信封、给调用方的「下一步动作」。
//
// 它**不是**「HTTP 错误的统一出口」，本文件不设 Retry-After，也不写请求标识
// （本站没有请求标识这回事）。Retry-After 只由真正知道退避秒数的调用方设置：
// 选源冷却在 chat_select.go 的 chatRejectNoSource，failover 失败在 chat_write.go。
// 在这里统一补头做不到——本文件拿到的只是一个数字状态码，「该退避几秒」在别处。
//
// 从 server_part2.go 拆出：那里已有 writeJSON / clientAPIError / itoa 等
// 通用工具，而这里放的是「错误响应应该长什么样」的业务决策，
// 混在一起会让 server_part2.go 超 200 行且职责不清。
//
// 关联：errcodes.go（错误码登记表与 error.type 派生规则）、
// httpjson.go（writeJSON / clientAPIError / itoa 的实现）。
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

// writeClientError 写一条 OpenAI 兼容的错误响应；typ 为空时按状态码派生
//
// 与 clientAPIError 的区别只有这一条：**typ 为空就派生**。不补 Retry-After
// （见文件头），也不做别的跨字段处理——别指望它顺手修好什么。
//
// 为什么只有一个调用方（chat_write.go 的流式失败路径）：它存在的前提是
// 「调用方自己给不出 error.type」。那条路径手上只有 upstream 状态码与归一码，
// upstreamFailType 仍可能返回空串，于是需要「空则按状态码派生」兜底；
// 其余调用点都非常清楚自己该写 403 key_type_mismatch / 429 rate_limit_exceeded
// 之类，直接调 clientAPIError 更直白。新代码若同样拿不准类型再用本函数，
// 不要为「统一出口」把已知类型的调用点改成它。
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

// protocolErrorEnvelope Anthropic / Responses 协议的错误信封
//
// 这两个协议的错误事件形状与 OpenAI 不同，多一层顶层 "type":"error"：
//
//	Anthropic  event: error / {"type":"error","error":{"type":"...","message":"..."}}
//	Responses  event: error / {"type":"error","error":{...}}
//
// 少这层 type，官方 SDK 会把该事件当成未知类型静默忽略——
// 客户端于是只看到流提前结束，拿不到任何错误原因。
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

// streamErrorMessage 组装流式错误帧的完整文案（原因 + 下一步）
//
// 上游原文（reason）只在调试模式下附上：它对终端用户无用，
// 且可能带源名/模型真名等内部信息。生产环境只给脱敏后的可操作指引。
func streamErrorMessage(reason string, code int) string {
	base := "本次生成未能完成：" + streamErrorHint(code)
	if r := strings.TrimSpace(reason); r != "" && DebugEnabled() {
		base += "（上游原因：" + app.TruncRunesEllipsis(r, 300) + "）"
	}
	return base
}
