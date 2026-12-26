// WorkBuddy 定时续期：项目独占刷新（插件已禁用）时的后台保活。
//
// 为什么需要它：请求路径只在 401 时兜底刷新，若账号长期没有请求，
// accessToken 到期后不会主动续；本任务每 6 小时检查一次，距过期不足
// 7 天或 expiresAtMs 缺失时用 refreshToken 换新 token 并回写。
//
// 安全边界：凭据只在内存中解密；日志只记成功/失败数量，不记 token。
package app

import (
	"log"
	"strconv"
	"time"
)

const (
	// 检查频率：每 6 小时一次（启动时先跑一次）
	workbuddyRefreshEvery = 6 * time.Hour
	// 提前 7 天续期，避免到期当天才发现
	workbuddyRefreshAheadLoop = 7 * 24 * 3600
	// 防重入锁与节流标记
	workbuddyRefreshLoopLock = "wb:refresh:loop"
	workbuddyRefreshLastKey  = "wb:refresh:last"
)

// RefreshWorkBuddyTokens 主动检查并续期所有 WorkBuddy 源账号。
//
// force=true 时忽略 6 小时节流（诊断/手动调用用）。
// 返回成功/失败账号数；失败通常是 refreshToken 已被上游吊销，需要重新登录。
func (a *App) RefreshWorkBuddyTokens(force bool) (okN, failN int) {
	if a == nil || a.DB == nil || a.Redis == nil {
		return 0, 0
	}
	if !force {
		if v, err := a.Redis.Get(workbuddyRefreshLastKey); err == nil && v != "" {
			if ts, e := strconv.ParseInt(v, 10, 64); e == nil &&
				time.Now().Unix()-ts < int64(workbuddyRefreshEvery/time.Second) {
				return 0, 0
			}
		}
	}
	locked, err := a.Redis.SetNX(workbuddyRefreshLoopLock, "1")
	if err != nil || !locked {
		return 0, 0
	}
	a.Redis.Expire(workbuddyRefreshLoopLock, 600)
	defer a.Redis.Del(workbuddyRefreshLoopLock)
	// 先写节流标记：即使本轮中途失败，也不会每分钟重复打上游。
	a.Redis.SetEX(workbuddyRefreshLastKey, int(workbuddyRefreshEvery/time.Second),
		strconv.FormatInt(time.Now().Unix(), 10))

	rows, err := a.DB.Query("SELECT id FROM api_sources WHERE protocol = 'workbuddy' AND status = 1 ORDER BY id")
	if err != nil {
		return 0, 0
	}
	for _, src := range rows {
		sid := intOf(src, "id")
		for _, sk := range a.SourceKeysEnabled(sid) {
			kid := intOf(sk, "id")
			// 401/刷新失败的账号退避 24 小时，避免每 6 小时反复打上游；
			// 手动一键续期成功后由 refreshOneWorkBuddy 清掉这个标记。
			denyKey := "wb:refresh:denied:" + Itoa(kid)
			if v, e := a.Redis.Get(denyKey); e == nil && v != "" {
				continue
			}
			cred := WorkBuddyParseCredential(a.SourceKeyPlain(sk))
			if cred == nil || cred.RefreshToken == "" || !workbuddyShouldRefresh(cred) {
				continue
			}
			fresh := a.WorkBuddyRefresh(cred, kid)
			if fresh == nil || fresh == cred || fresh.AccessToken == "" {
				a.Redis.SetEX(denyKey, 24*3600, "1")
				failN++
				continue
			}
			a.Redis.Del(denyKey)
			okN++
			a.invalidateSourceKeys(sid)
			// 串行间隔 300ms，避免同一出口短时间内连续刷新触发风控。
			time.Sleep(300 * time.Millisecond)
		}
	}
	if okN+failN > 0 {
		log.Printf("WorkBuddy 定时续期：成功 %d / 失败 %d", okN, failN)
	}
	return okN, failN
}

// maybeRefreshWorkBuddy 调度器入口：到期前自动续期（每 6 小时节流，异步执行）
func (s *workerTasks) maybeRefreshWorkBuddy() {
	go s.app.RefreshWorkBuddyTokens(false)
}

// workbuddyShouldRefresh 是否需要在本次任务里续期
//
// 距过期不足 7 天，或 expiresAtMs 缺失（旧凭据），都尝试一次；
// 刷新失败时由 WorkBuddyRefresh 保持原凭据，不会把好的 token 弄丢。
func workbuddyShouldRefresh(c *WorkBuddyCred) bool {
	if c == nil || c.RefreshToken == "" {
		return false
	}
	if c.ExpiresAtMs <= 0 {
		return true
	}
	return (c.ExpiresAtMs/1000)-time.Now().Unix() < workbuddyRefreshAheadLoop
}

// invalidateSourceKeys 刷新后清密钥缓存，避免请求/检查继续读旧 token
func (a *App) invalidateSourceKeys(sourceID int) {
	if a == nil || sourceID <= 0 {
		return
	}
	if a.Redis != nil {
		a.Redis.Del("source_keys:" + Itoa(sourceID))
	}
	if a.l1 != nil {
		a.l1.del("sk:" + Itoa(sourceID))
	}
}
