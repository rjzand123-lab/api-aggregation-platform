// 会话 ID 归一化：多协议显式标识提取、来源优先级、字符清洗与降级标记。
// 详细决策记录已移入知识库与提交说明。
package app

import (
	"strings"
	"unicode/utf8"
)

// 配置键与归一化上限
const (
	// SettingSessionIDFallbackEnabled 无显式会话标识时是否允许指纹降级绑定（默认 1）
	SettingSessionIDFallbackEnabled = "session_id_fallback_enabled"
	// SessionIDMaxLen 归一化会话 ID 长度上限（与表列 varchar(191) 对齐）
	SessionIDMaxLen = 191
)

// 会话 ID 来源标识（写入 SessionRoute.Source 与审计表）
const (
	SessionSourceClientHeader  = "client_header"
	SessionSourceClientBody    = "client_body"
	SessionSourceGateway       = "gateway"
	SessionSourceAnthropicMeta = "anthropic_metadata"
	SessionSourcePrevResponse  = "previous_response_id"
	SessionSourceFallback      = "fingerprint_fallback"
	// SessionSourceGatewayGenerated 客户端未传会话 ID、由平台按首条消息+时间戳生成
	SessionSourceGatewayGenerated = "gateway_generated"
)

// SessionIDSourceLabel 来源标识的中文展示文案（管理端/日志用）
func SessionIDSourceLabel(source string) string {
	switch source {
	case SessionSourceClientHeader:
		return "客户端会话头"
	case SessionSourceClientBody:
		return "客户端请求体会话字段"
	case SessionSourceGateway:
		return "网关下发回传"
	case SessionSourceAnthropicMeta:
		return "Anthropic metadata 会话段"
	case SessionSourcePrevResponse:
		return "previous_response_id 链"
	case SessionSourceFallback:
		return "降级指纹绑定"
	case SessionSourceGatewayGenerated:
		return "平台生成"
	}
	return "未知来源"
}

// NormalizeSessionID 归一化一次请求的会话 ID。
//
// 来源优先级：客户端显式会话头 → 网关下发回传头 → 请求体会话字段 →
// Anthropic metadata.user_id 会话段 → previous_response_id → 降级 (clientKeyID, fingerprint)。
// 禁止仅凭首条用户消息或 system prompt 文本哈希生成会话身份：本函数不读 messages。
func NormalizeSessionID(protocol string, headers map[string]string, body map[string]any,
	clientKeyID int, fallbackFP string) (sessionID string, source string) {

	if raw, src := extractExplicitSessionID(protocol, headers, body); raw != "" {
		if id := sanitizeSessionID(raw); id != "" {
			return id, src
		}
	}
	if fallbackFP != "" && clientKeyID > 0 {
		if fp := sanitizeSessionID(fallbackFP); fp != "" {
			return "fb_" + Itoa(clientKeyID) + "_" + fp, SessionSourceFallback
		}
	}
	return "", ""
}

// SessionIDFallbackEnabled 指纹降级绑定是否开启（默认开启）
func (a *App) SessionIDFallbackEnabled() bool {
	if a == nil {
		return true
	}
	v := strings.ToLower(strings.TrimSpace(a.SettingGet(SettingSessionIDFallbackEnabled, "1")))
	switch v {
	case "0", "false", "off", "no":
		return false
	}
	return true
}

// NormalizeSessionIDFor 按配置开关执行归一化：降级关闭时无显式标识返回空。
func (a *App) NormalizeSessionIDFor(protocol string, headers map[string]string, body map[string]any,
	clientKeyID int, fallbackFP string) (string, string) {

	id, src := NormalizeSessionID(protocol, headers, body, clientKeyID, fallbackFP)
	if src == SessionSourceFallback && !a.SessionIDFallbackEnabled() {
		return "", ""
	}
	return id, src
}

// extractExplicitSessionID 按优先级取第一个显式会话标识（未清洗）
func extractExplicitSessionID(protocol string, headers map[string]string, body map[string]any) (string, string) {
	for _, k := range []string{"X-Session-Id", "X-Conversation-Id", "X-Chat-Id"} {
		if v := strings.TrimSpace(headerOf(headers, k)); v != "" {
			return v, SessionSourceClientHeader
		}
	}
	// 其它客户端会话别名头（与 sessionidentity_native.go 字段表一致）
	for _, k := range []string{"X-Claude-Code-Session-Id", "X-Session-Affinity", "Session-Id", "Session_Id", "X-Thread-Id"} {
		if v := strings.TrimSpace(headerOf(headers, k)); v != "" {
			return v, SessionSourceClientHeader
		}
	}
	for _, k := range []string{"X-Aiapigo-Session-Id", "X-Gateway-Session-Id"} {
		if v := strings.TrimSpace(headerOf(headers, k)); v != "" {
			return v, SessionSourceGateway
		}
	}
	if v := bodyString(body, "session_id", "session-id", "conversation_id", "chat_id", "thread_id", "user"); strings.TrimSpace(v) != "" {
		return strings.TrimSpace(v), SessionSourceClientBody
	}
	if v := nestedString(body, "conversation", "id"); strings.TrimSpace(v) != "" {
		return strings.TrimSpace(v), SessionSourceClientBody
	}
	if v := anthropicMetadataSession(body); v != "" {
		return v, SessionSourceAnthropicMeta
	}
	if v := previousResponseSession(protocol, body); v != "" {
		return v, SessionSourcePrevResponse
	}
	return "", ""
}

// anthropicMetadataSession 取 Anthropic metadata 的会话段：session_id 优先，
// 其次 user_id 中 `_session_` 之后的段（Claude Code 的 user_..._session_<id> 形状）。
func anthropicMetadataSession(body map[string]any) string {
	m, ok := body["metadata"].(map[string]any)
	if !ok || m == nil {
		return ""
	}
	if s, _ := m["session_id"].(string); strings.TrimSpace(s) != "" {
		return strings.TrimSpace(s)
	}
	uid, _ := m["user_id"].(string)
	uid = strings.TrimSpace(uid)
	if i := strings.Index(uid, "_session_"); i >= 0 {
		if seg := strings.TrimSpace(uid[i+len("_session_"):]); seg != "" {
			return seg
		}
	}
	return ""
}

// previousResponseSession Responses 的 previous_response_id 链（形状校验后采用）
func previousResponseSession(protocol string, body map[string]any) string {
	if body == nil {
		return ""
	}
	v, _ := body["previous_response_id"].(string)
	v = strings.TrimSpace(v)
	if v == "" || len(v) > 128 {
		return ""
	}
	return v
}

// sanitizeSessionID 清洗会话 ID：trim、长度上限 191 字节、
// 仅保留 [A-Za-z0-9._-]，其余字节转义为 _XX（十六进制），避免 Redis 键注入与 `:` 分段混淆。
func sanitizeSessionID(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); {
		r, size := utf8.DecodeRuneInString(s[i:])
		if r == utf8.RuneError && size == 1 {
			b.WriteString(hexEscape(s[i]))
			i++
			continue
		}
		if size == 1 && safeSessionByte(s[i]) {
			b.WriteByte(s[i])
		} else {
			for j := 0; j < size; j++ {
				b.WriteString(hexEscape(s[i+j]))
			}
		}
		i += size
	}
	out := b.String()
	if len(out) > SessionIDMaxLen {
		out = out[:SessionIDMaxLen]
	}
	return out
}

// safeSessionByte 允许原样保留的字符（不含 `:`，避免旧键按冒号分段时歧义）
func safeSessionByte(c byte) bool {
	switch {
	case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9':
		return true
	case c == '.', c == '_', c == '-':
		return true
	}
	return false
}

// hexEscape 单字节转义为 _XX
func hexEscape(c byte) string {
	const hexdig = "0123456789abcdef"
	return "_" + string([]byte{hexdig[c>>4], hexdig[c&0x0f]})
}
