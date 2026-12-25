// 请求原文保留（阶段 5.8）：默认关闭（raw_request_store=0），开启后也只在
// raw_request_store_prompt=1 时保留 messages 正文，否则替换占位；凭据键始终递归脱敏；
// 存 raw_requests 表，按 raw_request_keep_days 过期清理。
package app

import (
	"encoding/json"
	"log"
	"strings"
	"time"
)

// 阶段 5 原文保留配置键（已登记 internal/config/registry.go）
const (
	SettingRawRequestStore       = "raw_request_store"
	SettingRawRequestKeepDays    = "raw_request_keep_days"
	SettingRawRequestStorePrompt = "raw_request_store_prompt"
)

// RawRequestRetentionEnabled 是否开启原文保留（默认关闭）
func (a *App) RawRequestRetentionEnabled() bool {
	if a == nil {
		return false
	}
	return strings.TrimSpace(a.SettingGet(SettingRawRequestStore, "0")) == "1"
}

// rawRequestKeepDays 保留天数（1~365，越界回退 7）
func (a *App) rawRequestKeepDays() int {
	n := a.SettingInt(SettingRawRequestKeepDays, 7)
	if n < 1 || n > 365 {
		return 7
	}
	return n
}

// rawRequestStorePrompt 是否保留提示词正文（默认 0=替换占位）
func (a *App) rawRequestStorePrompt() bool {
	return strings.TrimSpace(a.SettingGet(SettingRawRequestStorePrompt, "0")) == "1"
}

// MaybeStoreRawRequest 按开关决定是否保存脱敏后的请求原文。
//
// 关闭 / requestID 为空 / DB 不可用时直接返回；任何失败只告警不阻断请求。
func (a *App) MaybeStoreRawRequest(requestID string, body map[string]any) {
	if a == nil || a.DB == nil || requestID == "" || !a.RawRequestRetentionEnabled() {
		return
	}
	sanitized, promptRedacted := redactRawRequestBody(body, a.rawRequestStorePrompt())
	raw, err := json.Marshal(sanitized)
	if err != nil {
		log.Printf("[rawretention] 序列化请求原文失败（不影响本次响应）：%v", err)
		return
	}
	redactedFlag := 0
	if promptRedacted {
		redactedFlag = 1
	}
	expires := a.Now().AddDate(0, 0, a.rawRequestKeepDays()).In(a.locOrUTC()).Format("2006-01-02 15:04:05")
	if _, _, err := a.DB.Exec(
		`INSERT INTO raw_requests (request_id, body_json, prompt_redacted, expires_at)
		 VALUES (?, ?, ?, ?)
		 ON DUPLICATE KEY UPDATE body_json = VALUES(body_json),
		   prompt_redacted = VALUES(prompt_redacted), expires_at = VALUES(expires_at)`,
		truncateUTF8(requestID, 64), string(raw), redactedFlag, expires); err != nil {
		log.Printf("[rawretention] 写请求原文失败（不影响本次响应）：%v", err)
	}
}

// rawRequestSensitiveKeys 凭据/会话类键（递归脱敏，大小写不敏感）
var rawRequestSensitiveKeys = map[string]bool{
	"authorization": true,
	"cookie":        true,
	"set-cookie":    true,
	"api_key":       true,
	"apikey":        true,
	"x-api-key":     true,
	"x_api_key":     true,
	"access_token":  true,
	"secret":        true,
	"password":      true,
	"credential":    true,
	"credentials":   true,
}

// rawRequestIsSensitiveKey 判断键名是否属于凭据类
func rawRequestIsSensitiveKey(key string) bool {
	lk := strings.ToLower(strings.TrimSpace(key))
	if lk == "" {
		return false
	}
	if rawRequestSensitiveKeys[lk] {
		return true
	}
	for _, bad := range []string{"authorization", "cookie", "api_key", "apikey", "x-api-key", "secret", "password", "credential"} {
		if strings.Contains(lk, bad) {
			return true
		}
	}
	return false
}

// redactRawRequestBody 深拷贝并脱敏请求体。
//
// 返回 (脱敏后的请求体, 是否替换了提示词正文)。storePrompt=false 时把
// messages[*].content 与 system 文本替换为占位，但保留消息条数与角色结构。
func redactRawRequestBody(body map[string]any, storePrompt bool) (map[string]any, bool) {
	if body == nil {
		return nil, false
	}
	out, _ := redactRawValue(body, storePrompt, false).(map[string]any)
	promptRedacted := false
	if out != nil && !storePrompt {
		if _, ok := out["messages"]; ok {
			promptRedacted = true
		}
		if s, ok := out["system"].(string); ok && s != "" {
			promptRedacted = true
		}
	}
	return out, promptRedacted
}

// redactRawValue 递归脱敏：凭据键整值替换；提示词相关键按 storePrompt 处理。
func redactRawValue(v any, storePrompt bool, inMessages bool) any {
	switch t := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(t))
		for k, val := range t {
			if rawRequestIsSensitiveKey(k) {
				out[k] = "[REDACTED]"
				continue
			}
			lk := strings.ToLower(k)
			if lk == "content" || lk == "text" || lk == "system" || lk == "prompt" {
				if !storePrompt {
					out[k] = redactPromptValue(val)
					continue
				}
			}
			out[k] = redactRawValue(val, storePrompt, inMessages)
		}
		return out
	case []any:
		out := make([]any, len(t))
		for i, e := range t {
			out[i] = redactRawValue(e, storePrompt, inMessages)
		}
		return out
	default:
		return v
	}
}

// redactPromptValue 把提示词正文替换为占位；保留块数组结构（只替换 text）
func redactPromptValue(v any) any {
	switch t := v.(type) {
	case string:
		if t == "" {
			return t
		}
		return "[redacted prompt]"
	case []any:
		out := make([]any, len(t))
		for i, e := range t {
			if m, ok := e.(map[string]any); ok {
				cp := make(map[string]any, len(m))
				for k, val := range m {
					if strings.EqualFold(k, "text") {
						cp[k] = "[redacted prompt]"
						continue
					}
					cp[k] = val
				}
				out[i] = cp
				continue
			}
			out[i] = redactPromptValue(e)
		}
		return out
	default:
		return v
	}
}

// RawRequestDiag 按 request_id 查询未过期的脱敏原文（管理端诊断用）。
func (a *App) RawRequestDiag(requestID string) (map[string]any, bool) {
	if a == nil || a.DB == nil || requestID == "" {
		return nil, false
	}
	row, err := a.DB.QueryRow(
		`SELECT request_id, body_json, prompt_redacted, created_at, expires_at
		   FROM raw_requests
		  WHERE request_id = ? AND (expires_at IS NULL OR expires_at > NOW())
		  LIMIT 1`, truncateUTF8(requestID, 64))
	if err != nil || row == nil {
		return nil, false
	}
	var body any
	if raw := strOf(row, "body_json"); raw != "" {
		_ = json.Unmarshal([]byte(raw), &body)
	}
	return map[string]any{
		"request_id":      strOf(row, "request_id"),
		"body":            body,
		"prompt_redacted": intOf(row, "prompt_redacted"),
		"created_at":      row["created_at"],
		"expires_at":      row["expires_at"],
	}, true
}

// CleanupExpiredRawRequests 清理过期原文（返回删除条数；DB 不可用返回 0）。
func (a *App) CleanupExpiredRawRequests() int {
	if a == nil || a.DB == nil {
		return 0
	}
	rowsAffected, _, err := a.DB.Exec(
		`DELETE FROM raw_requests WHERE expires_at IS NOT NULL AND expires_at < ?`,
		time.Now().In(a.locOrUTC()).Format("2006-01-02 15:04:05"))
	if err != nil {
		log.Printf("[rawretention] 清理过期原文失败：%v", err)
		return 0
	}
	return int(rowsAffected)
}
