// 本文件由 kiro_upstream.go 按职责拆分而来（原文件超 200 行硬上限）。
package app

import (
	"encoding/json"
	"strings"
	"time"
)

// KiroRefreshToken 用 refresh_token 换新 token（对齐 PHP kiro_refresh_token）
//
// AWS 每次 refresh 可能轮换 refreshToken，并发续期会把旧 token 用废，
// 因此回写前抢 Redis 短锁；没抢到返回 nil，调用方沿用手上的 token。
func (a *App) KiroRefreshToken(c *KiroCred, sourceKeyID int) *KiroCred {
	if c.RefreshToken == "" || c.ClientID == "" || c.ClientSecret == "" {
		return nil
	}

	// 并发锁（与 PHP kiro_refresh_and_persist 一致）
	if sourceKeyID > 0 && a.Redis != nil {
		locked, err := a.Redis.SetNXEx("kiro_refresh_lock:"+itoa(sourceKeyID), "1", 20)
		if err != nil || !locked {
			return nil
		}
		defer a.Redis.Del("kiro_refresh_lock:" + itoa(sourceKeyID))
	}

	url := KiroOIDCURL("/token", c.Region)
	body, _ := json.Marshal(map[string]any{
		"clientId":     c.ClientID,
		"clientSecret": c.ClientSecret,
		"grantType":    "refresh_token",
		"refreshToken": c.RefreshToken,
	})
	headers := []HeaderKV{
		{"Content-Type", "application/json"},
		{"Accept", "application/json"},
		{"User-Agent", "aws-sdk-js/1.0.34 KiroIDE-" + KiroClientVersion},
	}
	up := &UpstreamRequest{URL: url, Headers: headers, Payload: body}
	res := a.forwardRaw(up, 20*time.Second)
	if res.Err != nil || res.HTTP < 200 || res.HTTP >= 300 {
		return nil
	}
	var j map[string]any
	if json.Unmarshal(res.Body, &j) != nil {
		return nil
	}
	access := strings.TrimSpace(firstNonEmpty(strOf(j, "accessToken"), strOf(j, "access_token")))
	if access == "" {
		return nil
	}

	// kiro_credential_from_token
	exp := nowMilli() + 3600000
	if in := strOf(j, "expiresIn"); in != "" {
		if f, ok := toFloat(in); ok && f > 0 {
			exp = (time.Now().Unix() + int64(f)) * 1000
		}
	} else if in2 := strOf(j, "expires_in"); in2 != "" {
		if f, ok := toFloat(in2); ok && f > 0 {
			exp = (time.Now().Unix() + int64(f)) * 1000
		}
	}
	refresh := firstNonEmpty(strOf(j, "refreshToken"), strOf(j, "refresh_token"))
	if refresh == "" {
		refresh = c.RefreshToken
	}
	fresh := &KiroCred{
		ClientID:     c.ClientID,
		ClientSecret: c.ClientSecret,
		AccessToken:  access,
		RefreshToken: refresh,
		ExpiresAtMs:  exp,
		ProfileArn:   c.ProfileArn,
		Region:       c.Region,
	}

	// 回写 source_keys
	if sourceKeyID > 0 {
		if enc, err := a.KeyEncrypt(KiroSerializeCredential(fresh)); err == nil {
			a.DB.Exec("UPDATE source_keys SET key_value = ? WHERE id = ?", enc, sourceKeyID)
		}
	}
	return fresh
}
