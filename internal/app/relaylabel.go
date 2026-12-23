// 反代来源的「账号展示串」：只输出截断信息，绝不回显完整凭据。
package app

import (
	"encoding/json"
	"strings"
)

// RelayAccountLabel 按协议提取账号展示串；无法识别时返回「—」
func RelayAccountLabel(protocol, credentialJSON string) string {
	raw := strings.TrimSpace(credentialJSON)
	if raw == "" {
		return "—"
	}
	var data map[string]any
	if err := json.Unmarshal([]byte(raw), &data); err != nil || data == nil {
		// iFlow 允许直接填裸 API Key（见 relay.py 的凭据提示），
		// 这类凭据不是 JSON，按 Key 前缀展示而不是误报「格式异常」。
		if protocol == "iflow" && !strings.HasPrefix(raw, "{") {
			return runePrefix(raw, 4) + "***"
		}
		// 支付宝同样允许直接贴裸 API Key（非 JSON）
		if protocol == "alipay" && !strings.HasPrefix(raw, "{") {
			return runePrefix(raw, 4) + "***"
		}
		// 豆包同样允许直接粘贴裸 Cookie 头（非 JSON），按 sessionid 前缀展示
		if protocol == "doubao" {
			pairs := doubaoCookiePairs(raw)
			if v := pairs["sessionid"]; v != "" {
				return runePrefix(v, 4) + "***"
			}
			return "凭据格式异常（缺少 sessionid）"
		}
		return "凭据格式异常"
	}
	str := func(key string) string {
		switch v := data[key].(type) {
		case string:
			return strings.TrimSpace(v)
		case float64, bool, int64, int:
			return strings.TrimSpace(strOf(map[string]any{"v": v}, "v"))
		}
		return ""
	}
	join := func(parts ...string) string {
		out := make([]string, 0, len(parts))
		for _, p := range parts {
			if p != "" {
				out = append(out, p)
			}
		}
		if len(out) == 0 {
			return "—"
		}
		return strings.Join(out, " · ")
	}

	switch protocol {
	case "workbuddy":
		// 例：2bf0d2fc… · www.workbuddy.ai
		uid := str("uid")
		if uid != "" {
			uid = runePrefix(uid, 8) + "…"
		}
		return join(uid, str("domain"))

	case "qoder", "qwen-code":
		uid := str("uid")
		if uid == "" {
			return "—"
		}
		return runePrefix(uid, 8)

	case "kiro":
		// 例：us-east-1 · …a1b2c3（profileArn 末 6 位足以区分账号）
		arn := str("profileArn")
		if arn != "" {
			arn = "…" + runeSuffix(arn, 6)
		}
		return join(str("region"), arn)

	case "iflow":
		key := str("apiKey")
		if key == "" {
			return "—"
		}
		return runePrefix(key, 4) + "***"

	case "gemini-cli":
		project := str("project_id")
		if project == "" {
			return "—"
		}
		return runePrefix(project, 12)

	case "doubao":
		// 豆包凭据是浏览器会话：只展示 sessionid 前 4 位，绝不回显完整 cookie
		cookie := str("cookie")
		if cookie == "" {
			// 裸 cookie 串形态：credentialJSON 本身不是 JSON，走不到这里，
			// 由下面的 fallback 兜底
			return "—"
		}
		pairs := doubaoCookiePairs(cookie)
		if v := pairs["sessionid"]; v != "" {
			return runePrefix(v, 4) + "***"
		}
		return "—"

	case "alipay":
		key := str("apiKey")
		if key == "" {
			return "—"
		}
		return runePrefix(key, 4) + "***"

	case "trae":
		// 例：张三 · UID uid-778…（账号名 + userId 前 8 位）
		uid := str("userId")
		if uid != "" {
			uid = "UID " + runePrefix(uid, 8)
		}
		return join(str("username"), uid)
	}
	return "—"
}

// runePrefix 取前 n 个字符（按 rune 计，避免把多字节字符截断成乱码）
func runePrefix(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n])
}

// runeSuffix 取末 n 个字符（按 rune 计）
func runeSuffix(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[len(r)-n:])
}
