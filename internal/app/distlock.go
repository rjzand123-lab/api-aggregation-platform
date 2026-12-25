// 定时任务分布式锁：Redis SET NX EX + token 释放/续期，Redis 不可用时退化为进程内互斥。
package app

import (
	"log"
	"sync"
	"time"
)

const (
	distLockPrefix     = "lock:"
	distLockDefaultTTL = 300
)

// distLockReleaseScript 仅当持有者 token 一致才删除
const distLockReleaseScript = `
if redis.call('GET', KEYS[1]) == ARGV[1] then
  return redis.call('DEL', KEYS[1])
end
return 0
`

// distLockRenewScript 仅当持有者 token 一致才续期
const distLockRenewScript = `
if redis.call('GET', KEYS[1]) == ARGV[1] then
  redis.call('EXPIRE', KEYS[1], ARGV[2])
  return 1
end
return 0
`

// localLock 进程内互斥（Redis 不可用时的退化实现），token 与到期时间防误释放
type localLock struct {
	token string
	until time.Time
}

var (
	localLocksMu sync.Mutex
	localLocks   = map[string]*localLock{}
	distLockWarn sync.Once
)

// distLockHeavyTTL 重任务锁 TTL（秒）：重任务可能跑几分钟，持有期间自动续期
const distLockHeavyTTL = 900

// keepDistLock 持有期间定期续期，返回停止函数（调用方 defer 它）。
//
// 续期间隔 TTL/3；续期失败（锁已丢/Redis 不可用）则停止，不再空转。
func (a *App) keepDistLock(name, token string, ttlSeconds int) func() {
	if a == nil || token == "" || ttlSeconds < 6 {
		return func() {}
	}
	stop := make(chan struct{})
	done := make(chan struct{})
	go func() {
		defer close(done)
		t := time.NewTicker(time.Duration(ttlSeconds/3) * time.Second)
		defer t.Stop()
		for {
			select {
			case <-stop:
				return
			case <-t.C:
				if !a.DistLockRenew(name, token, ttlSeconds) {
					return
				}
			}
		}
	}()
	return func() {
		close(stop)
		<-done
	}
}

// DistLockAcquire 获取任务锁：Redis SET NX EX，token 随机生成。
//
// 返回 (token, ok)；ok=false 表示已被其它持有者占用，调用方跳过本轮。
// Redis 不可用时退化为进程内互斥并告警一次；ttlSeconds<=0 取默认 300 秒。
func (a *App) DistLockAcquire(name string, ttlSeconds int) (string, bool) {
	if name == "" {
		return "", false
	}
	if ttlSeconds <= 0 {
		ttlSeconds = distLockDefaultTTL
	}
	token := NewLeaseToken("")
	if a != nil && a.Redis != nil {
		ok, err := a.Redis.SetNXEx(distLockPrefix+name, token, ttlSeconds)
		if err == nil {
			return token, ok
		}
		distLockWarn.Do(func() {
			log.Printf("任务锁: Redis 不可用（%v），退化为进程内互斥", err)
		})
	}
	// 退化路径：进程内互斥，TTL 到期自动视为空闲
	now := time.Now()
	localLocksMu.Lock()
	defer localLocksMu.Unlock()
	if cur, ok := localLocks[name]; ok && cur.until.After(now) && cur.token != token {
		return "", false
	}
	localLocks[name] = &localLock{token: token, until: now.Add(time.Duration(ttlSeconds) * time.Second)}
	return token, true
}

// DistLockRelease 释放任务锁：Lua GET==token 才 DEL；退化模式同理校验 token。
//
// 返回空串成功，否则中文错误（仅用于诊断，调用方一般不关心）。
func (a *App) DistLockRelease(name, token string) string {
	if name == "" || token == "" {
		return "锁名称或 token 为空"
	}
	if a != nil && a.Redis != nil {
		v, err := a.Redis.Do("EVAL", distLockReleaseScript, 1,
			a.Redis.Key(distLockPrefix+name), token)
		if err == nil {
			if n, _ := v.(int64); n == 1 {
				return ""
			}
			return "锁未由当前持有者持有，未释放"
		}
	}
	localLocksMu.Lock()
	defer localLocksMu.Unlock()
	if cur, ok := localLocks[name]; ok && cur.token == token {
		delete(localLocks, name)
		return ""
	}
	return "锁未由当前持有者持有，未释放"
}

// DistLockRenew 续期任务锁：Lua GET==token 才 EXPIRE，返回是否续期成功。
func (a *App) DistLockRenew(name, token string, ttlSeconds int) bool {
	if name == "" || token == "" {
		return false
	}
	if ttlSeconds <= 0 {
		ttlSeconds = distLockDefaultTTL
	}
	if a != nil && a.Redis != nil {
		v, err := a.Redis.Do("EVAL", distLockRenewScript, 1,
			a.Redis.Key(distLockPrefix+name), token, ttlSeconds)
		if err == nil {
			n, _ := v.(int64)
			return n == 1
		}
	}
	localLocksMu.Lock()
	defer localLocksMu.Unlock()
	if cur, ok := localLocks[name]; ok && cur.token == token {
		cur.until = time.Now().Add(time.Duration(ttlSeconds) * time.Second)
		return true
	}
	return false
}
