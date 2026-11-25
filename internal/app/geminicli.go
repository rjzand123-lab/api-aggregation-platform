// Gemini CLI（Google Code Assist）反代协议（protocol=gemini-cli）。
//
// 上游是 Code Assist 私有 JSON，不是 OpenAI / Gemini 公开协议：
//
//	POST {CODE_ASSIST}/v1internal:generateContent             （非流式）
//	POST {CODE_ASSIST}/v1internal:streamGenerateContent?alt=sse（流式）
//	body {model, project, request:{contents, systemInstruction?, generationConfig?, tools?}}
//
// 响应统一包在 `response` 字段里。
//
// 对齐 PHP common/geminicli-{auth,token,project,upstream,messages,tools,response,stream,catalog}.php。
//
// 凭据是桌面端 ~/.gemini/oauth_creds.json（OAuth 回环回调在用户桌面，
// 服务端只能粘贴），项目号由 loadCodeAssist 自动发现并缓存。
//
// ⚠ client_secret 是 Google 认定的密钥形态（GitHub push protection 会拒推），
// 必须从 config 读取，不写死在源码里。缺这段时该渠道不可用（refresh 时给明确提示）。
package app

import (
	"encoding/json"
	"strings"
	"time"
)

const (
	// GeminiOAuthTokenURL 刷新端点
	GeminiOAuthTokenURL = "https://oauth2.googleapis.com/token"
	// GeminiOAuthClientID Gemini CLI desktop OAuth 客户端（公开常量）
	GeminiOAuthClientID = "681255809395-oo8ft2oprdrnp9e3aqf6av3hmdib135j.apps.googleusercontent.com"
	// GeminiOAuthScope 官方 CLI 申请的 scope
	GeminiOAuthScope = "https://www.googleapis.com/auth/cloud-platform https://www.googleapis.com/auth/userinfo.email"
	// GeminiCodeAssist Code Assist 平面（项目发现与推理同源）
	GeminiCodeAssist = "https://cloudcode-pa.googleapis.com"
	// GeminiAPIVersion Code Assist 私有 API 版本（不是公开的 v1beta）
	GeminiAPIVersion = "v1internal"
	// GeminiCLIVersion 伪装 CLI 版本（上游按此识别客户端）
	GeminiCLIVersion = "0.31.0"
	// GeminiAPIClient 伪装 SDK 标识
	GeminiAPIClient = "google-genai-sdk/1.41.0 gl-node/v22.19.0"
	// GeminiRefreshAheadMs access_token 提前续期阈值（Google 默认有效期 1h）
	GeminiRefreshAheadMs = 300000
	// GeminiRefreshLockTTL 续期并发锁 TTL（秒）
	GeminiRefreshLockTTL = 20
	// GeminiProjectTTL 项目缓存 TTL（秒）
	GeminiProjectTTL = 3600
)

// GeminiCredential Gemini CLI 凭据（与桌面端 oauth_creds.json 形状一致）
type GeminiCredential struct {
	AccessToken  string
	RefreshToken string
	ExpiresAtMs  int64
	Scope        string
	TokenType    string
	ProjectID    string
}

// GeminiOAuthClientSecret 从 config 读取 client_secret
//
// 不写进源码：这是 Google 认定的密钥形态，GitHub push protection 会直接拒绝推送。
// 新部署环境缺这段时该渠道不可用（会在 refresh 时给出明确中文提示），不影响其他渠道。
func (a *App) GeminiOAuthClientSecret() string {
	return strings.TrimSpace(a.Cfg.GeminiCLI.ClientSecret)
}

// GeminiParseCredential 解析明文凭据；形状不符返回 nil
func GeminiParseCredential(plain string) *GeminiCredential {
	plain = strings.TrimSpace(plain)
	if plain == "" || len(plain) > 16384 || plain[0] != '{' {
		return nil
	}
	var j map[string]any
	if err := json.Unmarshal([]byte(plain), &j); err != nil || j == nil {
		return nil
	}
	access := strings.TrimSpace(firstNonEmptyStr(j, "access_token", "accessToken"))
	refresh := strings.TrimSpace(firstNonEmptyStr(j, "refresh_token", "refreshToken"))
	if access == "" && refresh == "" {
		return nil
	}
	c := &GeminiCredential{
		AccessToken:  access,
		RefreshToken: refresh,
		ExpiresAtMs:  int64(firstInt(j, "expiry_date", "expiresAtMs")),
		Scope:        strings.TrimSpace(strOf(j, "scope")),
		TokenType:    strings.TrimSpace(strOf(j, "token_type")),
		ProjectID:    strings.TrimSpace(firstNonEmptyStr(j, "project_id", "cloudaicompanionProject")),
	}
	if c.Scope == "" {
		c.Scope = GeminiOAuthScope
	}
	if c.TokenType == "" {
		c.TokenType = "Bearer"
	}
	return c
}

// GeminiSerializeCredential 序列化凭据（写库 / 返回管理员），保持 raw oauth_creds.json 形状
func GeminiSerializeCredential(c *GeminiCredential) string {
	scope := c.Scope
	if scope == "" {
		scope = GeminiOAuthScope
	}
	tokenType := c.TokenType
	if tokenType == "" {
		tokenType = "Bearer"
	}
	out := map[string]any{
		"access_token":  c.AccessToken,
		"refresh_token": c.RefreshToken,
		"expiry_date":   c.ExpiresAtMs,
		"scope":         scope,
		"token_type":    tokenType,
	}
	if c.ProjectID != "" {
		out["project_id"] = c.ProjectID
	}
	b, err := json.Marshal(out)
	if err != nil {
		return ""
	}
	return string(b)
}

// GeminiNeedsRefresh 距过期不足阈值即需续期；有效期未知时不盲目刷新
func GeminiNeedsRefresh(c *GeminiCredential) bool {
	if c == nil || c.ExpiresAtMs <= 0 {
		return false
	}
	return c.ExpiresAtMs-nowMs() < GeminiRefreshAheadMs
}

// GeminiTokenPrefix 只留前 6 位（日志/错误/回显一律用它，禁止输出完整 token）
func GeminiTokenPrefix(token string) string {
	if token == "" {
		return ""
	}
	if len(token) <= 6 {
		return token + "…"
	}
	return token[:6] + "…"
}

// GeminiMask 把已知敏感串从文本里抹掉（上游错误体会回显 token 片段）
func GeminiMask(text string, secrets []string) string {
	for _, s := range secrets {
		if len(s) > 6 {
			text = strings.ReplaceAll(text, s, s[:6]+"…")
		}
	}
	return text
}

// geminiHTTP 通用 JSON/表单请求
func (a *App) geminiHTTP(endpoint string, headers []HeaderKV, body string, method string) (int, string, error) {
	up := &UpstreamRequest{URL: endpoint, Headers: headers}
	if method == "" {
		method = "POST"
	}
	if method == "POST" {
		up.Payload = []byte(body)
	}
	res := a.probeHTTP(method, endpoint, headers, up.Payload, 25*time.Second)
	if res.Err != nil {
		return 0, "", res.Err
	}
	return res.HTTP, string(res.Body), nil
}
