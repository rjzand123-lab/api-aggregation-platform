// 密钥租约的 token 化实现：owner 校验、旧值兼容与续期。
package app

import (
	crand "crypto/rand"
	"encoding/hex"
	"log"
	"sync"
	"time"
)

const (
	leaseAcquireScript = `
local old = redis.call('GET', KEYS[1])
if old == false or old == '1' then
  redis.call('SET', KEYS[1], ARGV[1], 'EX', ARGV[2])
  return 1
end
return 0
`
	leaseReleaseScript = `
if redis.call('GET', KEYS[1]) == ARGV[1] then
  return redis.call('DEL', KEYS[1])
end
return 0
`
	leaseRenewScript = `
if redis.call('GET', KEYS[1]) == ARGV[1] then
  redis.call('EXPIRE', KEYS[1], ARGV[2])
  return 1
end
return 0
`
)

// KeyLeaseAcquireToken 以 owner token 抢租约：SET klease:<id> <token> NX EX 600。
//
// 旧值 "1" 视为无 owner（过渡期兼容，允许新请求覆盖）；Redis 不可用放行 true。
func (a *App) KeyLeaseAcquireToken(keyID int, token string) bool {
	if keyID <= 0 {
		return false
	}
	if a.Redis == nil {
		return !a.Cluster
	}
	if a.Cluster && token == "" {
		return false
	}
	if token == "" {
		token = "1"
	}
	if !a.leaseTokenEnabled() {
		ok, err := a.Redis.SetNXEx(keyLeaseKey(keyID), "1", keyLeaseTTL)
		if err != nil {
			return true
		}
		return ok
	}
	v, err := a.Redis.Do("EVAL", leaseAcquireScript, 1, a.Redis.Key(keyLeaseKey(keyID)),
		token, keyLeaseTTL)
	if err != nil {
		leaseWarnOnce.Do(func() {
			leaseWarnLog("密钥租约: Redis 不可用（" + err.Error() + "），按部署模式降级")
		})
		return !a.Cluster
	}
	n, _ := v.(int64)
	return n == 1
}

// KeyLeaseReleaseToken 释放租约：Lua GET==token 才 DEL，防止误删他人租约。
func (a *App) KeyLeaseReleaseToken(keyID int, token string) {
	if keyID <= 0 || a.Redis == nil {
		return
	}
	if a.Cluster && token == "" {
		return
	}
	if token == "" || !a.leaseTokenEnabled() {
		_, _ = a.Redis.Del(keyLeaseKey(keyID))
		return
	}
	_, _ = a.Redis.Do("EVAL", leaseReleaseScript, 1, a.Redis.Key(keyLeaseKey(keyID)), token)
}

// KeyLeaseRenewToken 续期：Lua GET==token 才 EXPIRE，返回是否续期成功。
func (a *App) KeyLeaseRenewToken(keyID int, token string) bool {
	if keyID <= 0 || a.Redis == nil {
		return false
	}
	if a.Cluster && token == "" {
		return false
	}
	if token == "" || !a.leaseTokenEnabled() {
		_ = a.Redis.SetEX(keyLeaseKey(keyID), keyLeaseTTL, "1")
		return true
	}
	v, err := a.Redis.Do("EVAL", leaseRenewScript, 1, a.Redis.Key(keyLeaseKey(keyID)),
		token, keyLeaseTTL)
	if err != nil {
		return false
	}
	n, _ := v.(int64)
	return n == 1
}

// KeyLeaseRenewLoopToken 持有期间定期续期（只续自己的 token），直到 stop 关闭。
func (a *App) KeyLeaseRenewLoopToken(keyID int, token string, stop <-chan struct{}) {
	if keyID <= 0 || token == "" {
		return
	}
	t := time.NewTicker(keyLeaseRenewEvery)
	defer t.Stop()
	for {
		select {
		case <-stop:
			return
		case <-t.C:
			if !a.KeyLeaseRenewToken(keyID, token) {
				return // 租约已丢失：继续续只是空转，由请求结束释放
			}
		}
	}
}

// leaseTokenEnabled 读 dispatch_lease_token 开关（默认开）
func (a *App) leaseTokenEnabled() bool {
	if a == nil {
		return true
	}
	if a.l1 == nil && a.DB == nil {
		return true
	}
	return a.Cluster || a.SettingBool("dispatch_lease_token")
}

// NewLeaseToken 生成请求级租约 token（request id 优先，缺失时随机派生）。
func NewLeaseToken(requestID string) string {
	if requestID != "" {
		return "req:" + requestID
	}
	var b [16]byte
	if _, err := crand.Read(b[:]); err != nil {
		return "lease:" + Itoa(int(time.Now().UnixNano()))
	}
	return "lease:" + hex.EncodeToString(b[:])
}

var (
	leaseWarnOnce sync.Once
	leaseWarnLog  = log.Print
)
