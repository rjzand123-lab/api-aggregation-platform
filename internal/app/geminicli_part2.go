// 本文件由 geminicli.go 按职责拆分而来（原文件超 200 行硬上限）。
package app

import (
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// geminiCredentialFromToken token 响应 → 凭据（保留旧 refresh_token / project_id；
// Google 也可能轮换 refresh）
func geminiCredentialFromToken(doc map[string]any, old *GeminiCredential) *GeminiCredential {
	expMs := nowMs() + 3600000
	if in, ok := doc["expires_in"]; ok && in != nil {
		if f, ok := toFloat(in); ok && f > 0 {
			expMs = time.Now().Unix()*1000 + int64(f*1000)
		}
	}
	c := &GeminiCredential{
		AccessToken:  strings.TrimSpace(strOf(doc, "access_token")),
		RefreshToken: strings.TrimSpace(strOf(doc, "refresh_token")),
		ExpiresAtMs:  expMs,
		Scope:        strings.TrimSpace(strOf(doc, "scope")),
		TokenType:    strings.TrimSpace(strOf(doc, "token_type")),
	}
	if c.TokenType == "" {
		c.TokenType = "Bearer"
	}
	if old != nil {
		if c.RefreshToken == "" {
			c.RefreshToken = old.RefreshToken
		}
		if c.Scope == "" {
			c.Scope = old.Scope
		}
		c.ProjectID = old.ProjectID
	}
	return c
}

// GeminiRefreshResult 刷新结果
type GeminiRefreshResult struct {
	OK         bool
	Credential *GeminiCredential
	HTTP       int
	Error      string
	Body       string
}

// GeminiRefreshToken 用 refresh_token 换新 token
func (a *App) GeminiRefreshToken(c *GeminiCredential) GeminiRefreshResult {
	if c == nil || strings.TrimSpace(c.RefreshToken) == "" {
		return GeminiRefreshResult{Error: "凭据里没有 refresh_token，无法自动续期（请重新粘贴 oauth_creds.json）"}
	}
	secret := a.GeminiOAuthClientSecret()
	if secret == "" {
		return GeminiRefreshResult{Error: "服务端未配置 Gemini CLI 的 OAuth client_secret（common/config.php 的 gemini_cli.client_secret），该渠道暂不可用"}
	}
	form := "client_id=" + url.QueryEscape(GeminiOAuthClientID) +
		"&client_secret=" + url.QueryEscape(secret) +
		"&refresh_token=" + url.QueryEscape(c.RefreshToken) +
		"&grant_type=refresh_token"
	httpCode, body, err := a.geminiHTTP(GeminiOAuthTokenURL, []HeaderKV{
		{"Content-Type", "application/x-www-form-urlencoded"},
		{"Accept", "application/json"},
	}, form, "POST")
	if err != nil {
		return GeminiRefreshResult{Error: "网络错误：" + err.Error()}
	}
	var j map[string]any
	if json.Unmarshal([]byte(body), &j) != nil {
		j = nil
	}
	at := strings.TrimSpace(strOf(j, "access_token"))
	if httpCode < 200 || httpCode >= 300 || at == "" {
		// 上游错误体可能回显 refresh_token 片段，一律先脱敏再外传
		secrets := []string{c.RefreshToken, c.AccessToken}
		rawMsg := firstNonEmptyStr(j, "error_description", "error")
		reason := "上游未返回说明"
		if rawMsg != "" {
			reason = GeminiMask(rawMsg, secrets)
		}
		return GeminiRefreshResult{
			HTTP:  httpCode,
			Error: "Google 拒绝刷新（HTTP " + strconv.Itoa(httpCode) + "）：" + reason,
			Body:  GeminiMask(body, secrets),
		}
	}
	return GeminiRefreshResult{OK: true, Credential: geminiCredentialFromToken(j, c), HTTP: httpCode}
}

// GeminiPersistCredential 把凭据密文回写 source_keys（keyID=0 时只返回，不落库）
func (a *App) GeminiPersistCredential(c *GeminiCredential, keyID int) {
	if keyID <= 0 {
		return
	}
	if enc, err := a.KeyEncrypt(GeminiSerializeCredential(c)); err == nil {
		a.DB.Exec("UPDATE source_keys SET key_value = ? WHERE id = ?", enc, keyID)
	}
}

// GeminiRefreshAndPersist 续期并回写（抢不到锁返回 nil，本次沿用旧 token，上游 401 会暴露）
func (a *App) GeminiRefreshAndPersist(c *GeminiCredential, keyID int) *GeminiCredential {
	if keyID <= 0 {
		res := a.GeminiRefreshToken(c)
		if !res.OK {
			return nil
		}
		return res.Credential
	}
	lockKey := "geminicli_refresh_lock:" + strconv.Itoa(keyID)
	locked, err := a.Redis.SetNX(lockKey, "1")
	if err != nil || !locked {
		return nil
	}
	a.Redis.Expire(lockKey, GeminiRefreshLockTTL)
	defer a.Redis.Del(lockKey)

	res := a.GeminiRefreshToken(c)
	if !res.OK || res.Credential == nil {
		return nil
	}
	a.GeminiPersistCredential(res.Credential, keyID)
	return res.Credential
}

// GeminiResolveCredential 取本次请求可用凭据（必要时先续期）；解析失败返回 nil
func (a *App) GeminiResolveCredential(plainKey string, sourceKeyID int) *GeminiCredential {
	c := GeminiParseCredential(plainKey)
	if c == nil {
		return nil
	}
	if !GeminiNeedsRefresh(c) || c.RefreshToken == "" {
		return c
	}
	if fresh := a.GeminiRefreshAndPersist(c, sourceKeyID); fresh != nil {
		return fresh
	}
	return c
}

// ---------------------------------------------------------------- 项目发现

// geminiProjectCacheKey 缓存键：用 refresh_token 指纹（access_token 每次续期都变，不能做键）
func geminiProjectCacheKey(c *GeminiCredential) string {
	seed := c.RefreshToken
	if seed == "" {
		seed = c.AccessToken
	}
	sum := sha1.Sum([]byte(seed))
	return "geminicli_project:" + hex.EncodeToString(sum[:])
}

// geminiProjectFromResponse 从 loadCodeAssist 响应里取项目号（string 或 {id:...} 两种形状都兜）
func geminiProjectFromResponse(doc map[string]any) string {
	v, ok := doc["cloudaicompanionProject"]
	if !ok || v == nil {
		return ""
	}
	switch x := v.(type) {
	case map[string]any:
		return strings.TrimSpace(strOf(x, "id"))
	case string:
		return strings.TrimSpace(x)
	}
	return ""
}
