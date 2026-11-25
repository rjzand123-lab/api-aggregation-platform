// iFlow（心流）反代协议（protocol=iflow）。
//
// iFlow 是唯一「API Key 直填」的反代渠道：没有 OAuth 回环、没有 refresh_token，
// 也接受裸 Key 字符串（管理员从控制台复制后直接粘贴）。
//
// 上游是标准 OpenAI 兼容接口（https://apis.iflow.cn/v1/chat/completions），
// 请求体原样透传，本文件只做三件事：补 Bearer、补官方 CLI 身份头、按 stream 语义对齐。
//
// 对齐 PHP common/iflow-auth.php + common/iflow-upstream.php + common/iflow-catalog.php。
package app

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
)

const (
	// IFlowDefaultChatURL 缺省对话地址（标准 OpenAI 兼容，请求体原样透传）
	IFlowDefaultChatURL = "https://apis.iflow.cn/v1/chat/completions"
	// IFlowModelsURL 模型目录地址（该端点是否实现由上游决定，404/405 时退化静态表）
	IFlowModelsURL = "https://apis.iflow.cn/v1/models"
	// IFlowUserAgent 官方 CLI 身份 UA（上游按它识别客户端）
	IFlowUserAgent = "iFlow-Cli"
)

// iflowKeyOK Key 形状校验：8-4096 个非空白字符。
//
// 不限定前缀（不同控制台签发格式可能不同），但要挡住空串、超长，
// 以及会造成请求头注入的 CR/LF/空白。
func iflowKeyOK(key string) bool {
	if len(key) < 8 || len(key) > 4096 {
		return false
	}
	for i := 0; i < len(key); i++ {
		switch key[i] {
		case ' ', '\t', '\r', '\n', '\v', '\f':
			return false
		}
	}
	return true
}

// IFlowCredential iFlow 凭据
type IFlowCredential struct {
	APIKey      string
	ExpiresAtMs int64
}

// IFlowParseCredential 解析明文凭据；裸 Key 自动包装。
func IFlowParseCredential(plain string) *IFlowCredential {
	plain = strings.TrimSpace(plain)
	if plain == "" || len(plain) > 8192 {
		return nil
	}
	if plain[0] != '{' {
		if !iflowKeyOK(plain) {
			return nil
		}
		return &IFlowCredential{APIKey: plain}
	}
	var j map[string]any
	if err := json.Unmarshal([]byte(plain), &j); err != nil {
		return nil
	}
	key := strings.TrimSpace(firstNonEmptyStr(j, "apiKey", "api_key", "key"))
	if !iflowKeyOK(key) {
		return nil
	}
	return &IFlowCredential{
		APIKey:      key,
		ExpiresAtMs: int64(firstInt(j, "expiresAtMs", "expires_at_ms")),
	}
}

// IFlowMaskKey 日志脱敏：只保留前 4 位 + 长度，绝不输出完整 Key。
func IFlowMaskKey(key string) string {
	n := len(key)
	if n == 0 {
		return "(空)"
	}
	if n <= 4 {
		return "****（长度 " + strconv.Itoa(n) + "）"
	}
	return key[:4] + "****（长度 " + strconv.Itoa(n) + "）"
}

// iflowEndpoint 推理地址：后台配置的 base_url 优先（完整含 /chat/completions），否则用官方地址。
func iflowEndpoint(src map[string]any) string {
	base := strings.TrimRight(strings.TrimSpace(strOf(src, "base_url")), "/")
	if base != "" {
		return base
	}
	return IFlowDefaultChatURL
}

// iflowUpstreamHeaders 上游请求头（源自定义头由 mergeExtraHeaders 统一追加）
func iflowUpstreamHeaders(apiKey string, stream bool) []HeaderKV {
	accept := "application/json"
	if stream {
		accept = "text/event-stream"
	}
	return []HeaderKV{
		{"Authorization", "Bearer " + apiKey},
		{"Content-Type", "application/json"},
		{"Accept", accept},
		{"Cache-Control", "no-cache"},
		{"Accept-Encoding", "identity"},
		{"User-Agent", IFlowUserAgent},
	}
}

// iflowPrepareBody 请求体透传：只按调用方语义对齐 stream 标记，
// 其余字段（tools/temperature/…）原样保留。
//
// 已知坑（PHP 报告 3.5）：glm-* / deepseek-r1 需要注入 thinking 参数，
// 但官方字段名/取值尚未拿到可核对证据（不同版本可能是 enable_thinking /
// thinking / reasoning_effort）。按「不改请求体」实现最简版——错误字段会被上游 400。
func iflowPrepareBody(body map[string]any, stream bool) map[string]any {
	if stream {
		body["stream"] = true
	} else if _, ok := body["stream"]; ok {
		body["stream"] = false
	}
	return body
}

// IFlowAppError 识别 iFlow 的应用层错误信封。
//
// 实测：无效 Key 时上游返回 HTTP 200 + {"status":"434","msg":"Invalid apiKey..."}，
// 而不是 HTTP 401——必须按错误处理，否则会被当成正常回复。
// 返回空串表示不是错误信封。
func IFlowAppError(raw string) string {
	var j map[string]any
	if err := json.Unmarshal([]byte(raw), &j); err != nil || j == nil {
		return ""
	}
	// 有 choices / data 说明是正常响应
	if _, ok := j["choices"]; ok {
		return ""
	}
	if _, ok := j["data"]; ok {
		return ""
	}
	msg, hasMsg := j["msg"]
	if _, hasStatus := j["status"]; !hasMsg || !hasStatus {
		return ""
	}
	return "iFlow 返回错误（status=" + strOf(j, "status") + "）：" + fmt.Sprint(msg)
}

// IFlowStreamError 流式请求下的应用层错误识别。
//
// iFlow 可能回 HTTP 200 + JSON 信封（如 {"status":"434","msg":...}）。
// 返回非空字符串表示「这一帧是错误、不是 SSE」，调用方应中断并上报。
func IFlowStreamError(chunk string) string {
	head := strings.TrimLeft(chunk, " \t\r\n")
	if head == "" || head[0] != '{' {
		return ""
	}
	var j map[string]any
	msg := "上游返回非流式错误响应"
	if err := json.Unmarshal([]byte(head), &j); err == nil && j != nil {
		if v, ok := j["msg"]; ok {
			msg = fmt.Sprint(v)
		}
	}
	return "上游错误：" + msg
}
