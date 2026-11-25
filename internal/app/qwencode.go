// Qwen Code（阿里通义 CLI）反代协议（protocol=qwen-code）。
//
// 上游是**标准 OpenAI 兼容**接口（dashscope compatible-mode），请求体可直接透传，
// 本协议只做三件事：补 Bearer 头、补官方 CLI 身份头、按 stream 标记回填。
//
// 凭据是 OAuth 设备码登录结果（RFC 8628 + PKCE），access token 过期前 30s
// 用 refresh_token 续期并密文回写 source_keys。
//
// 对齐 PHP common/qwencode-auth.php + qwencode-token.php + qwencode-device.php
// + qwencode-upstream.php + qwencode-catalog.php。
//
// ⚠ 2026-11-09 实测（PHP 侧记录）：本机出口 IP 被 chat.qwen.ai 的 WAF 拦截
// （device/code 与 token 均返回 405 HTML），且官方免费额度已于 2026-04-15 停用。
// 代码就绪，等出口 IP/代理可用后再启用。
package app

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"strings"
	"time"
)

const (
	// QwenClientID 官方桌面客户端 client_id（公开的客户端标识，非密钥）
	QwenClientID = "f0304373b74a44d2b584a3fb70ca9e56"
	// QwenScope 申请的权限范围
	QwenScope = "openid profile email model.completion"
	// QwenOAuthBase OAuth 主机
	QwenOAuthBase = "https://chat.qwen.ai"
	// QwenDeviceCodeURL 设备码端点
	QwenDeviceCodeURL = QwenOAuthBase + "/api/v1/oauth2/device/code"
	// QwenTokenURL 换 token / 刷新端点
	QwenTokenURL = QwenOAuthBase + "/api/v1/oauth2/token"
	// QwenDeviceGrant 设备码 grant_type
	QwenDeviceGrant = "urn:ietf:params:oauth:grant-type:device_code"
	// QwenRefreshAheadMs 提前续期阈值：报告要求 token 短效，提前 30s 刷新
	QwenRefreshAheadMs = 30000
	// QwenVerifierTTL 本地 code_verifier 映射保留时长（秒）
	QwenVerifierTTL = 600
	// QwenClientVersion 官方 CLI 版本号（UA 用；上游只要求形如 QwenCode/x.y.z）
	QwenClientVersion = "0.27.0"
	// QwenDefaultBaseURL 缺省推理基址
	QwenDefaultBaseURL = "https://dashscope.aliyuncs.com/compatible-mode/v1"
	// QwenChatPath 对话路径（拼在基址后）
	QwenChatPath = "/chat/completions"
	// qwenRefreshLockTTL 续期并发锁 TTL（秒）
	qwenRefreshLockTTL = 20
)

// QwenDefaultChatURL 缺省完整对话地址（后台「上游完整URL」预填值）
func QwenDefaultChatURL() string { return QwenDefaultBaseURL + QwenChatPath }

// QwenCredential 凭据结构
type QwenCredential struct {
	AccessToken  string
	RefreshToken string
	ExpiresAtMs  int64
	ResourceURL  string
	DeviceCode   string
}

// QwenPKCEPair 生成一对 PKCE 参数（RFC 7636 S256）
func QwenPKCEPair() (verifier, challenge string) {
	b := make([]byte, 32)
	if _, err := randRead(b); err != nil {
		return "", ""
	}
	verifier = base64.RawURLEncoding.EncodeToString(b)
	sum := sha256.Sum256([]byte(verifier))
	challenge = base64.RawURLEncoding.EncodeToString(sum[:])
	return verifier, challenge
}

// qwenBareTokenOK 裸 token 长度/字符形状（避免把任意文本当 token 发给上游）
func qwenBareTokenOK(s string) bool {
	if len(s) < 16 || len(s) > 4096 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		ok := c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' || c >= '0' && c <= '9' ||
			c == '.' || c == '_' || c == '~' || c == '-'
		if !ok {
			return false
		}
	}
	return true
}

// QwenParseCredential 解析明文凭据；也接受裸 access token（此时无法自动续期）。
func QwenParseCredential(plain string) *QwenCredential {
	plain = strings.TrimSpace(plain)
	if plain == "" || len(plain) > 8192 {
		return nil
	}
	if plain[0] != '{' {
		if !qwenBareTokenOK(plain) {
			return nil
		}
		return &QwenCredential{AccessToken: plain}
	}
	var j map[string]any
	if err := json.Unmarshal([]byte(plain), &j); err != nil || j == nil {
		return nil
	}
	token := strings.TrimSpace(firstNonEmptyStr(j, "accessToken", "access_token"))
	if token == "" || len(token) > 4096 {
		return nil
	}
	return &QwenCredential{
		AccessToken:  token,
		RefreshToken: strings.TrimSpace(firstNonEmptyStr(j, "refreshToken", "refresh_token")),
		ExpiresAtMs:  int64(firstInt(j, "expiresAtMs", "expiry_date")),
		ResourceURL:  strings.TrimSpace(firstNonEmptyStr(j, "resourceUrl", "resource_url")),
		DeviceCode:   strings.TrimSpace(strOf(j, "deviceCode")),
	}
}

// QwenSerializeCredential 序列化凭据（写库 / 返回管理员；空字段不落库）
func QwenSerializeCredential(c *QwenCredential) string {
	out := map[string]any{
		"accessToken":  c.AccessToken,
		"refreshToken": c.RefreshToken,
		"expiresAtMs":  c.ExpiresAtMs,
	}
	if c.ResourceURL != "" {
		out["resourceUrl"] = c.ResourceURL
	}
	if c.DeviceCode != "" {
		out["deviceCode"] = c.DeviceCode
	}
	b, err := json.Marshal(out)
	if err != nil {
		return ""
	}
	return string(b)
}

// qwenTokenExpiry 解析上游 expires_in / expires_at 为毫秒时间戳；无法判定时返回 0。
//
// 官方 CLI 用 expires_in（秒）→ expiry_date = now + expires_in*1000。
func qwenTokenExpiry(doc map[string]any) int64 {
	if in, ok := doc["expires_in"]; ok && in != nil {
		if f, ok := toFloat(in); ok && f > 0 {
			return time.Now().Unix()*1000 + int64(f*1000)
		}
	}
	if at, ok := doc["expires_at"]; ok && at != nil {
		if f, ok := toFloat(at); ok {
			if f < 1e12 {
				return int64(f * 1000)
			}
			return int64(f)
		}
	}
	return 0
}

// QwenNeedsRefresh 距过期不足阈值时判定需要续期（有效期未知返回 false）
func QwenNeedsRefresh(c *QwenCredential) bool {
	if c == nil || c.ExpiresAtMs <= 0 {
		return false // 有效期未知：交给上游 401 后由管理员重新登录，不盲目刷新
	}
	return c.ExpiresAtMs-nowMs() < QwenRefreshAheadMs
}
