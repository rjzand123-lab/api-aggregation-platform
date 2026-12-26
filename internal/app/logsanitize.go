// 统一脱敏与日志清洗（阶段 7 T7.13 / T7.15）：落盘、落库与接口回显共用。
// 与 rawretention.go 分工：那里按 JSON 键替换整值，这里处理自由文本。
package app

import (
	"regexp"
	"strings"
	"unicode/utf8"
)

// RedactedPlaceholder 整值抹掉时的占位
const RedactedPlaceholder = "[REDACTED]"

var (
	// reAPIKeyLike sk- 前缀 Key（OpenAI/DeepSeek/中转站常见形态）
	reAPIKeyLike = regexp.MustCompile(`\bsk-[A-Za-z0-9_\-]{4,}`)
	// reBearerHeader Authorization: Bearer xxx
	reBearerHeader = regexp.MustCompile(`(?i)\b(bearer|basic)\s+[A-Za-z0-9._~+/=\-]{4,}`)
	// reAuthHeader 完整 Authorization 头（含等号/冒号两种写法）
	reAuthHeader = regexp.MustCompile(`(?i)\b(authorization|x-api-key|api[_-]?key)\s*[:=]\s*("[^"]*"|\S+)`)
	// reAuthLine 把 «Authorization: 冒号后整段剩余值» 吃掉（含 Bearer/Basic 后的
	// token）：否则 Authorization: Bearer xxx 只会抹掉头名、token 仍明文落盘。
	// 值到行尾/引号/逗号/分号为止（同一行后续字段不误伤）。
	reAuthLine = regexp.MustCompile(`(?i)\b(authorization)\s*[:=]\s*[^\r\n;,"]*`)
	// reSensitiveKV 密码类字段：password=xxx、"password":"xxx"、password:xxx
	reSensitiveKV = regexp.MustCompile(`(?i)\b(pass_?word|passwd|pwd|secret|token|access[_-]?key|secret[_-]?key|client[_-]?secret|credential)\s*([:=])\s*("[^"]*"|[^&\s,;}"']+)`)
	// reURLQuery URL 查询串（只认 scheme://host/path? 形态，普通错误文案不误伤）
	reURLQuery = regexp.MustCompile(`([a-zA-Z][a-zA-Z0-9+.\-]*://[^\s"'<>?#]+)\?[^\s"'<>#]*`)
	// reUserInfo URL 里的 user:pass@
	reUserInfo = regexp.MustCompile(`([a-zA-Z][a-zA-Z0-9+.\-]*://)[^/\s@]+@`)
)

// MaskSecretValue 把密钥类值前缀化：保留前 6 位与后 4 位，中段抹星。
//
// 太短的值（<12）只留首字符 + ***，避免「前后缀拼回去几乎等于明文」。
func MaskSecretValue(s string) string {
	if s == "" {
		return ""
	}
	if len(s) < 12 {
		return s[:1] + "***"
	}
	return s[:6] + "****" + s[len(s)-4:]
}

// RedactKey 客户端/上游 API Key 统一前缀化（sk-xxxx****abcd）。
func RedactKey(s string) string {
	return MaskSecretValue(s)
}

// RedactAuthorization 把 Authorization 头值（Bearer/Basic xxx）抹成占位。
func RedactAuthorization(v string) string {
	v = strings.TrimSpace(v)
	if v == "" {
		return ""
	}
	if i := strings.IndexAny(v, " \t"); i > 0 {
		return v[:i] + " " + RedactedPlaceholder
	}
	return RedactedPlaceholder
}

// RedactHeaders 对一个 HTTP 头集合做脱敏（只保留头名与格式，值替换）。
// 用于把请求信息写日志/审计前统一处理；nil 返回空 map。
func RedactHeaders(h map[string]string) map[string]string {
	if len(h) == 0 {
		return map[string]string{}
	}
	out := make(map[string]string, len(h))
	for k, v := range h {
		switch strings.ToLower(strings.TrimSpace(k)) {
		case "authorization", "proxy-authorization":
			out[k] = RedactAuthorization(v)
		case "cookie", "set-cookie":
			out[k] = RedactedPlaceholder
		case "x-api-key", "x-signature":
			out[k] = RedactedPlaceholder
		default:
			out[k] = SanitizeLogText(v, 200)
		}
	}
	return out
}

// RedactMap 对字符串 map 的敏感键做替换（Password/Token 等），
// 其余值走 SanitizeLogText。用于审计 detail 等「键值对」场景。
func RedactMap(m map[string]string) map[string]string {
	if len(m) == 0 {
		return map[string]string{}
	}
	out := make(map[string]string, len(m))
	for k, v := range m {
		if isSensitiveFieldKey(k) {
			out[k] = RedactedPlaceholder
			continue
		}
		out[k] = SanitizeLogText(v, 500)
	}
	return out
}

// isSensitiveFieldKey 判断字段名是否属于「整值敏感」的键（密码/token/密钥）。
func isSensitiveFieldKey(k string) bool {
	lk := strings.ToLower(strings.TrimSpace(k))
	for _, bad := range []string{"password", "passwd", "pwd", "secret", "token", "api_key", "apikey", "x-api-key", "authorization", "cookie", "credential"} {
		if strings.Contains(lk, bad) {
			return true
		}
	}
	return false
}

// RedactText 对任意自由文本做统一脱敏：URL 凭据/查询串、Authorization 头、
// sk- Key、密码类字段。按顺序处理，先处理长模式再处理短模式，避免互相覆盖。
func RedactText(s string) string {
	if s == "" {
		return s
	}
	out := s
	out = reUserInfo.ReplaceAllString(out, "${1}"+RedactedPlaceholder+"@")
	out = reURLQuery.ReplaceAllString(out, "${1}?***")
	out = reAuthHeader.ReplaceAllStringFunc(out, redactAuthHeaderMatch)
	// Authorization 整段值（含 Bearer/Basic 后的 token）统一抹掉
	out = reAuthLine.ReplaceAllString(out, "${1}: "+RedactedPlaceholder)
	out = reBearerHeader.ReplaceAllString(out, "${1} "+RedactedPlaceholder)
	out = reAPIKeyLike.ReplaceAllStringFunc(out, redactAPIKeyMatch)
	out = reSensitiveKV.ReplaceAllStringFunc(out, redactSensitiveKVMatch)
	return out
}

// redactAuthHeaderMatch 只抹值：保留头名便于排查「哪个头泄露了」。
//
// 必须吃掉整段剩余值：Authorization: Bearer xxx 时，只保留到分隔符会把
// 「Bearer + token」原样留下（之前正是这个漏洞）。
func redactAuthHeaderMatch(m string) string {
	i := strings.IndexAny(m, ":=")
	if i < 0 {
		return RedactedPlaceholder
	}
	return m[:i+1] + " " + RedactedPlaceholder
}

// redactAPIKeyMatch 匹配到 sk- 形态的值 → 前缀化。
func redactAPIKeyMatch(m string) string {
	return MaskSecretValue(m)
}

// redactSensitiveKVMatch 只抹值：保留键名与分隔符（password=***）。
func redactSensitiveKVMatch(m string) string {
	i := strings.IndexAny(m, ":=")
	if i < 0 {
		return m
	}
	return m[:i+1] + RedactedPlaceholder
}

// RedactPromptSummary 提示词摘要：默认不落正文，只给「已脱敏 + 长度」占位；
// 空串返回空串（调用方据此判「没有摘要」）。
func RedactPromptSummary(s string) string {
	if s == "" {
		return ""
	}
	return "(已脱敏)长度 " + Itoa(utf8.RuneCountInString(s))
}

// SanitizeLogText 日志文本清洗：脱敏 + 控制字符转义 + 按 rune 截断。
//
// 控制字符转义防止日志行伪造/前端注入；先转义后截断（转义会变长）。
func SanitizeLogText(s string, maxRunes int) string {
	if s == "" {
		return ""
	}
	out := escapeControlChars(RedactText(s))
	if maxRunes > 0 {
		out = TruncRunesEllipsis(out, maxRunes)
	}
	return out
}

// escapeControlChars 把控制字符转成可见转义。
// 反斜杠先转成 \\，保证已有转义序列不会被二次解释成新的换行。
func escapeControlChars(s string) string {
	if !strings.ContainsAny(s, "\\\n\r\t\x00\x1b\u2028\u2029") && !hasOtherControl(s) {
		return s
	}
	var b strings.Builder
	b.Grow(len(s) + 16)
	for _, r := range s {
		switch r {
		case '\\':
			b.WriteString(`\\`)
		case '\n':
			b.WriteString(`\n`)
		case '\r':
			b.WriteString(`\r`)
		case '\t':
			b.WriteString(`\t`)
		case '\u2028':
			b.WriteString(`\u2028`)
		case '\u2029':
			b.WriteString(`\u2029`)
		default:
			if r < 0x20 || r == 0x7f {
				writeUnicodeEscape(&b, r)
				continue
			}
			b.WriteRune(r)
		}
	}
	return b.String()
}

// hasOtherControl 是否还有非 \n/\r/\t/\\ 的控制字符（避免每次都走 rune 循环）。
func hasOtherControl(s string) bool {
	for _, r := range s {
		if (r < 0x20 && r != '\n' && r != '\r' && r != '\t') || r == 0x7f {
			return true
		}
	}
	return false
}

// writeUnicodeEscape 写 \uXXXX（4 位小写十六进制，JSON/JS 均可解析）
func writeUnicodeEscape(b *strings.Builder, r rune) {
	const hexDigits = "0123456789abcdef"
	b.WriteString(`\u`)
	b.WriteByte(hexDigits[(r>>12)&0xf])
	b.WriteByte(hexDigits[(r>>8)&0xf])
	b.WriteByte(hexDigits[(r>>4)&0xf])
	b.WriteByte(hexDigits[r&0xf])
}
