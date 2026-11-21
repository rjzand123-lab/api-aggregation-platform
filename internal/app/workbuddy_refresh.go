// WorkBuddy token 刷新（protocol=workbuddy 专用）。
//
// 职责单一：只负责「拿 refreshToken 换新 accessToken」并回写数据库。
// 并发保护用 Redis 短锁：抢不到锁的进程直接返回原凭据（大概率另一进程已刷好，
// 下次请求自然读到新值），避免多 worker 同时刷新导致 refreshToken 轮换失效。
package app

import (
	"crypto/sha256"
	"encoding/json"
	"strconv"
	"strings"
	"time"
)

const (
	// 刷新接口超时
	workbuddyRefreshTimeout = 15 * time.Second
	// 并发刷新锁的持有时间
	workbuddyRefreshLockTTL = 20
)

func sha256Sum(b []byte) []byte {
	sum := sha256.Sum256(b)
	return sum[:]
}

// workbuddyRefreshHeaders 刷新接口的请求头（含 refreshToken 与客户端身份块）
func workbuddyRefreshHeaders(c *WorkBuddyCred) []HeaderKV {
	origin := WorkBuddyOrigin(c.Domain)
	headers := []HeaderKV{
		{"Accept", "application/json, text/plain, */*"},
		{"Content-Type", "application/json"},
		{"X-Requested-With", "XMLHttpRequest"},
		{"Origin", origin},
		{"Referer", origin + "/"},
		{"X-Product", "SaaS"},
		{"X-IDE-Type", "WorkBuddy"},
		{"X-IDE-Name", "WorkBuddy"},
		{"X-Private-Data", "true"},
		{"x-codebuddy-request", "1"},
		{"X-Refresh-Token", c.RefreshToken},
		{"X-Auth-Refresh-Source", "plugin"},
		{"Authorization", "Bearer " + c.AccessToken},
	}
	if c.UID != "" {
		headers = append(headers, HeaderKV{"X-User-Id", c.UID})
	}
	if c.Domain != "" {
		headers = append(headers, HeaderKV{"X-Domain", c.Domain})
	}
	return headers
}

// workbuddyRefreshToken 调用上游刷新接口换新 token
//
// 失败返回 nil（调用方按原 token 继续，可能 401）。
func (a *App) workbuddyRefreshToken(c *WorkBuddyCred) *WorkBuddyCred {
	if c.RefreshToken == "" {
		return nil
	}
	base := WorkBuddyChatBase(c.Domain)
	url := base + "/v2/plugin/auth/token/refresh"

	up := &UpstreamRequest{
		URL:     url,
		Headers: workbuddyRefreshHeaders(c),
		Payload: []byte{},
	}
	res := a.forwardRaw(up, workbuddyRefreshTimeout)
	if res.Err != nil || res.HTTP < 200 || res.HTTP >= 300 {
		return nil
	}
	var j struct {
		Code int `json:"code"`
		Data struct {
			AccessToken  string `json:"accessToken"`
			RefreshToken string `json:"refreshToken"`
			ExpiresIn    int64  `json:"expiresIn"`
			Domain       string `json:"domain"`
		} `json:"data"`
	}
	if err := json.Unmarshal(res.Body, &j); err != nil {
		return nil
	}
	if j.Code != 0 || j.Data.AccessToken == "" {
		return nil
	}
	fresh := &WorkBuddyCred{
		AccessToken:  j.Data.AccessToken,
		RefreshToken: j.Data.RefreshToken,
		UID:          c.UID,
		Domain:       c.Domain,
		EnterpriseID: c.EnterpriseID,
	}
	if fresh.RefreshToken == "" {
		fresh.RefreshToken = c.RefreshToken
	}
	if j.Data.Domain != "" {
		fresh.Domain = j.Data.Domain
	}
	if j.Data.ExpiresIn > 0 {
		fresh.ExpiresAtMs = (time.Now().Unix() + j.Data.ExpiresIn) * 1000
	}
	return fresh
}

// WorkBuddyRefresh 刷新并回写数据库（并发用 Redis 短锁保护）
func (a *App) WorkBuddyRefresh(c *WorkBuddyCred, sourceKeyID int) *WorkBuddyCred {
	if c == nil {
		return nil
	}
	if sourceKeyID <= 0 {
		return a.workbuddyRefreshToken(c)
	}
	lockKey := "wb_refresh_lock:" + strconv.Itoa(sourceKeyID)
	locked, err := a.Redis.SetNX(lockKey, "1")
	if err != nil || !locked {
		// 别的进程正在刷，本次用原 token
		return c
	}
	a.Redis.Expire(lockKey, workbuddyRefreshLockTTL)
	defer a.Redis.Del(lockKey)

	fresh := a.workbuddyRefreshToken(c)
	if fresh == nil {
		return c
	}
	// 回写数据库（必须加密）
	if enc, eerr := a.KeyEncrypt(WorkBuddySerializeCredential(fresh)); eerr == nil {
		a.DB.Exec("UPDATE source_keys SET key_value = ? WHERE id = ?", enc, sourceKeyID)
	}
	return fresh
}

// forwardRaw 最简化的 POST 转发（刷新/探活等内部调用用，不参与故障切换）
func (a *App) forwardRaw(up *UpstreamRequest, timeout time.Duration) *UpstreamResponse {
	// 复用 ForwardOnce 的实现，但保持独立入口以便将来单独调参
	src := map[string]any{}
	return a.ForwardOnce(src, up, false)
}

var _ = strings.TrimSpace
