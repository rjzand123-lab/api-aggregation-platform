// WorkBuddy token 刷新（protocol=workbuddy 专用）。
//
// 职责单一：只负责「拿 refreshToken 换新 accessToken」并回写数据库。
// 并发保护用 Redis 短锁：抢不到锁的进程直接返回原凭据（大概率另一进程已刷好，
// 下次请求自然读到新值），避免多 worker 同时刷新导致 refreshToken 轮换失效。
package app

import (
	"crypto/sha256"
	"encoding/json"
	"log"
	"strconv"
	"strings"
	"time"
)

const (
	// 刷新接口超时
	workbuddyRefreshTimeout = 15 * time.Second
	// 并发刷新锁的持有时间
	workbuddyRefreshLockTTL = 20
	// 刷新接口的 UA：与 DSH 插件 refreshHeaders 的 CLIENT_UA 一致（CLI 形态）。
	// 桌面 UA 是 chat 的身份；刷新路径上游按 CLI 校验，混用会被拒。
	workbuddyRefreshUA = "CLI/2.63.2 CodeBuddy/2.63.2"
)

func sha256Sum(b []byte) []byte {
	sum := sha256.Sum256(b)
	return sum[:]
}

// workbuddyRefreshHeaders 刷新接口的请求头（与 DSH WorkBuddy 插件 refreshHeaders 对齐）
//
// 2026-12-04 修正：此前照 App bundle 的写法用 "plugin"、且带了
// Authorization / X-CodeBuddy-Request / X-User-Id / X-Domain，实测所有账号
// 刷新都失败。对照 DSH 插件 dsh-connect-workbuddy 的 refreshHeaders：
//   - X-Auth-Refresh-Source = "workbuddy"（不是 "plugin"）
//   - refresh 路径**不带 Authorization**（它只用 X-Refresh-Token）
//   - 不带 Content-Type（无 body）
//   - 不带 X-CodeBuddy-Request / X-User-Id / X-Domain / Accept-Language
//   - 仅在企业账号时带 X-Enterprise-Id
//
// 这条链路"失败即掉登录"，字节必须与插件一致，不再凭 App bundle 的旧写法猜。
func workbuddyRefreshHeaders(c *WorkBuddyCred) []HeaderKV {
	origin := WorkBuddyOrigin(c.Domain)
	headers := []HeaderKV{
		{"Accept", "application/json, text/plain, */*"},
		{"X-Requested-With", "XMLHttpRequest"},
		{"Origin", origin},
		{"Referer", origin + "/"},
		{"User-Agent", workbuddyRefreshUA},
		{"X-Refresh-Token", c.RefreshToken},
		{"X-Auth-Refresh-Source", "workbuddy"},
	}
	if c.EnterpriseID != "" {
		headers = append(headers, HeaderKV{"X-Enterprise-Id", c.EnterpriseID})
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
	if res.Err != nil {
		// 只记错误类型/状态，不记请求头（X-Refresh-Token 在这里）。
		log.Printf("WorkBuddy 刷新失败: 网络错误 %v", res.Err)
		return nil
	}
	if res.HTTP < 200 || res.HTTP >= 300 {
		log.Printf("WorkBuddy 刷新失败: HTTP %d", res.HTTP)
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
		log.Printf("WorkBuddy 刷新失败: 上游 code=%d", j.Code)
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
	// 回写后清缓存：否则后续请求/检查仍会读到刷新前的 token（10s l1 + 30s Redis）。
	if row, qerr := a.DB.QueryRow("SELECT source_id FROM source_keys WHERE id = ?", sourceKeyID); qerr == nil && row != nil {
		if sid := intOf(row, "source_id"); sid > 0 {
			a.invalidateSourceKeys(sid)
		}
	}
	return fresh
}

// forwardRaw 最简化的 POST 转发（刷新/探活等内部调用用，不参与故障切换）
func (a *App) forwardRaw(up *UpstreamRequest, timeout time.Duration) *UpstreamResponse {
	// 复用 ForwardOnce 的实现，但保持独立入口以便将来单独调参
	src := map[string]any{}
	return a.ForwardOnce(src, up, false)
}

// workbuddyRetryCredential 401/403 兜底刷新：返回可直接重试的凭据 JSON
//
// 与 WorkBuddyResolveCredential 的分工：
//   - Resolve 在**请求前**按 expiresAtMs 判断是否需要刷新；
//   - 本函数在**收到 401/403 后**兜底刷新一次，覆盖旧凭据没有 expiresAtMs、
//     或本地时钟偏移导致 Resolve 没判断出来的情况。
//
// 刷新失败 / 没有 refreshToken / 抢不到并发锁（返回原 token）→ 空串，
// 调用方按原 401 处理，不重复打同一个坏 token。
func (a *App) workbuddyRetryCredential(src map[string]any, plainKey string) string {
	cred := WorkBuddyParseCredential(plainKey)
	if cred == nil || cred.RefreshToken == "" {
		return ""
	}
	fresh := a.WorkBuddyRefresh(cred, intOf(src, "_key_id"))
	if fresh == nil || fresh.AccessToken == "" || fresh.AccessToken == cred.AccessToken {
		return ""
	}
	return WorkBuddySerializeCredential(fresh)
}

var _ = strings.TrimSpace
