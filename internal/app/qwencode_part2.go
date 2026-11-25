// 本文件由 qwencode.go 按职责拆分而来（原文件超 200 行硬上限）。
package app

import (
	"encoding/json"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// qwenHTTPForm 发一次表单请求（官方 OAuth 端点只认表单，不认 JSON）
func (a *App) qwenHTTPForm(endpoint string, form map[string]string) (int, string, error) {
	var sb strings.Builder
	first := true
	for _, k := range sortedKeys(form) {
		if !first {
			sb.WriteByte('&')
		}
		first = false
		sb.WriteString(url.QueryEscape(k))
		sb.WriteByte('=')
		sb.WriteString(url.QueryEscape(form[k]))
	}
	up := &UpstreamRequest{
		URL: endpoint,
		Headers: []HeaderKV{
			{"Content-Type", "application/x-www-form-urlencoded"},
			{"Accept", "application/json"},
			// 与官方 CLI 同款身份；上游对空 UA 更易触发风控
			{"User-Agent", "QwenCode/" + QwenClientVersion + " (linux; x64)"},
		},
		Payload: []byte(sb.String()),
	}
	res := a.forwardRaw(up, 20*time.Second)
	if res.Err != nil {
		return 0, "", res.Err
	}
	return res.HTTP, string(res.Body), nil
}

// qwenCredentialFromToken token 端点响应 → 凭据结构（保留旧 refreshToken / resourceUrl）
func qwenCredentialFromToken(doc map[string]any, old *QwenCredential) *QwenCredential {
	c := &QwenCredential{
		AccessToken:  strOf(doc, "access_token"),
		RefreshToken: strOf(doc, "refresh_token"),
		ExpiresAtMs:  qwenTokenExpiry(doc),
		ResourceURL:  strings.TrimSpace(strOf(doc, "resource_url")),
	}
	if old != nil {
		if c.RefreshToken == "" {
			c.RefreshToken = old.RefreshToken
		}
		if c.ResourceURL == "" {
			c.ResourceURL = old.ResourceURL
		}
	}
	if c.ExpiresAtMs <= 0 {
		// 上游没给就保守按 1h
		c.ExpiresAtMs = nowMs() + 3600000
	}
	return c
}

// qwenRefreshToken 用 refresh_token 换新 token；失败返回 nil
// （调用方继续用旧 token，由上游 401 暴露）
func (a *App) qwenRefreshToken(c *QwenCredential) *QwenCredential {
	if c == nil || strings.TrimSpace(c.RefreshToken) == "" {
		return nil
	}
	httpCode, body, err := a.qwenHTTPForm(QwenTokenURL, map[string]string{
		"grant_type":    "refresh_token",
		"refresh_token": c.RefreshToken,
		"client_id":     QwenClientID,
	})
	if err != nil || httpCode < 200 || httpCode >= 300 {
		return nil
	}
	var j map[string]any
	if json.Unmarshal([]byte(body), &j) != nil || j == nil {
		return nil
	}
	if strOf(j, "access_token") == "" {
		return nil
	}
	return qwenCredentialFromToken(j, c)
}

// qwenRefreshAndPersist 续期并密文回写 source_keys（Redis 短锁防并发轮换）
func (a *App) qwenRefreshAndPersist(c *QwenCredential, sourceKeyID int) *QwenCredential {
	if sourceKeyID <= 0 {
		return a.qwenRefreshToken(c)
	}
	lockKey := "qwen_refresh_lock:" + strconv.Itoa(sourceKeyID)
	locked, err := a.Redis.SetNX(lockKey, "1")
	if err != nil || !locked {
		// 其它进程正在续期，本次沿用手上 token
		return nil
	}
	a.Redis.Expire(lockKey, qwenRefreshLockTTL)
	defer a.Redis.Del(lockKey)

	fresh := a.qwenRefreshToken(c)
	if fresh == nil {
		return nil
	}
	if enc, eerr := a.KeyEncrypt(QwenSerializeCredential(fresh)); eerr == nil {
		a.DB.Exec("UPDATE source_keys SET key_value = ? WHERE id = ?", enc, sourceKeyID)
	}
	return fresh
}

// QwenResolveCredential 取本次请求可用凭据（必要时先续期）；解析失败返回 nil
func (a *App) QwenResolveCredential(plainKey string, sourceKeyID int) *QwenCredential {
	c := QwenParseCredential(plainKey)
	if c == nil {
		return nil
	}
	if !QwenNeedsRefresh(c) {
		return c
	}
	// 没有 refresh_token 时无法续期，直接把旧 token 交给上游（401 会明确暴露）
	if strings.TrimSpace(c.RefreshToken) == "" {
		return c
	}
	if fresh := a.qwenRefreshAndPersist(c, sourceKeyID); fresh != nil {
		return fresh
	}
	return c
}

// qwenUserAgent 官方 CLI 身份 UA（上游按它识别客户端；缺了会更容易被限流/风控）
func qwenUserAgent() string {
	return "QwenCode/" + QwenClientVersion + " (linux; x64)"
}

// qwenEndpoint 凭据 → 推理地址
//
// 优先用后台配置的 base_url（完整含 /chat/completions），
// 未配置时按官方规则用 resourceUrl + /v1（缺省 dashscope）。
func qwenEndpoint(src map[string]any, c *QwenCredential) string {
	base := strings.TrimRight(strings.TrimSpace(strOf(src, "base_url")), "/")
	if base != "" {
		return base
	}
	resource := strings.TrimRight(strings.TrimSpace(c.ResourceURL), "/")
	if resource != "" {
		if !strings.HasPrefix(resource, "http://") && !strings.HasPrefix(resource, "https://") {
			resource = "https://" + resource
		}
		if strings.HasSuffix(resource, "/v1") {
			base = resource
		} else {
			base = resource + "/v1"
		}
		return base + QwenChatPath
	}
	return QwenDefaultChatURL()
}
