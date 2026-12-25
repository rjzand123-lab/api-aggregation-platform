// 账号/渠道的并发、RPM、TPM 计数（Redis 原子计数，故障一律放行）。
package app

import (
	"time"
)

const (
	acctConcTTL      = 600
	acctRateTTL      = 120
	acctCounterMin   = 60
	acctAnonymousKey = ""
)

// 并发占用：原子 INCR 并判上限；超限立即回退。KEYS[1]=引用计数 KEYS[2]=owner 哈希
const concAcquireScript = `
local c = redis.call('INCR', KEYS[1])
redis.call('EXPIRE', KEYS[1], ARGV[3])
if tonumber(ARGV[1]) > 0 and c > tonumber(ARGV[1]) then
  redis.call('DECR', KEYS[1])
  return 0
end
if ARGV[2] ~= '' then
  redis.call('HSET', KEYS[2], ARGV[2], '1')
  redis.call('EXPIRE', KEYS[2], ARGV[3])
end
return 1
`

// 并发释放：非空 token 必须命中 owner 哈希才 DECR（防误减他人占用）
const concReleaseScript = `
if ARGV[1] ~= '' then
  if redis.call('HEXISTS', KEYS[2], ARGV[1]) == 0 then
    return 0
  end
  redis.call('HDEL', KEYS[2], ARGV[1])
end
local v = redis.call('GET', KEYS[1])
if v and tonumber(v) > 0 then
  redis.call('DECR', KEYS[1])
  return 1
end
return 0
`

// RPM 命中：未达上限才 INCR（返回 0=未超限，1=已超限）
const rpmHitScript = `
local c = tonumber(redis.call('GET', KEYS[1]) or '0')
if c >= tonumber(ARGV[1]) then
  return 1
end
redis.call('INCR', KEYS[1])
redis.call('EXPIRE', KEYS[1], ARGV[2])
return 0
`

func concAcctKey(id int) string { return "conc:acct:" + Itoa(id) }
func concAcctOwner(id int) string {
	return "concown:acct:" + Itoa(id)
}
func rpmKey(id int, minute int64) string {
	return "rpm:acct:" + Itoa(id) + ":" + Itoa64(minute)
}
func tpmKey(id int, minute int64) string {
	return "tpm:acct:" + Itoa(id) + ":" + Itoa64(minute)
}
func concChKey(id int) string { return "conc:ch:" + Itoa(id) }
func concChOwner(id int) string {
	return "concown:ch:" + Itoa(id)
}

// acctMinute 当前分钟桶（Unix 分钟）
func acctMinute() int64 { return time.Now().Unix() / acctCounterMin }

// AccountConcurrencyTry 占用一个账号并发名额（不判上限，仅计数）。
//
// 成功返回 true 并需同 token 调用 AccountConcurrencyRelease；Redis 不可用放行 true。
func (a *App) AccountConcurrencyTry(accountID int, token string) bool {
	if accountID <= 0 {
		return false
	}
	return a.acctConcAcquire(accountID, 0, token)
}

// AccountConcurrencyAcquire 占用账号并发名额并判上限；limit nil/<=0 视为不限。
func (a *App) AccountConcurrencyAcquire(accountID int, limit *int, token string) bool {
	if accountID <= 0 {
		return false
	}
	lim := 0
	if limit != nil && *limit > 0 {
		lim = *limit
	}
	return a.acctConcAcquire(accountID, lim, token)
}

// acctConcAcquire 账号并发占用的统一实现
func (a *App) acctConcAcquire(accountID, limit int, token string) bool {
	if a == nil || a.Redis == nil {
		return true
	}
	v, err := a.Redis.Do("EVAL", concAcquireScript, 2,
		a.Redis.Key(concAcctKey(accountID)), a.Redis.Key(concAcctOwner(accountID)),
		limit, token, acctConcTTL)
	if err != nil {
		return true
	}
	n, _ := v.(int64)
	return n == 1
}

// AccountConcurrencyCurrent 只读当前账号并发数；Redis 不可用返回 0。
func (a *App) AccountConcurrencyCurrent(accountID int) int {
	if accountID <= 0 || a == nil || a.Redis == nil {
		return 0
	}
	v, err := a.Redis.Get(concAcctKey(accountID))
	if err != nil || v == "" {
		return 0
	}
	n := atoiSafe(v)
	if n < 0 {
		return 0
	}
	return n
}

// AccountConcurrencyRelease 释放账号并发名额（校验 owner，防误减）。
func (a *App) AccountConcurrencyRelease(accountID int, token string) {
	if accountID <= 0 || a == nil || a.Redis == nil {
		return
	}
	_, _ = a.Redis.Do("EVAL", concReleaseScript, 2,
		a.Redis.Key(concAcctKey(accountID)), a.Redis.Key(concAcctOwner(accountID)), token)
}

// AccountRPMHit 检查并记一次 RPM 命中；返回 true 表示已超出上限（应排除）。
//
// limit nil/<=0 视为不限返回 false；超限后不再累加；Redis 不可用放行 false。
func (a *App) AccountRPMHit(accountID int, limit *int) bool {
	if accountID <= 0 || limit == nil || *limit <= 0 || a == nil || a.Redis == nil {
		return false
	}
	v, err := a.Redis.Do("EVAL", rpmHitScript, 1,
		a.Redis.Key(rpmKey(accountID, acctMinute())), *limit, acctRateTTL)
	if err != nil {
		return false
	}
	n, _ := v.(int64)
	return n == 1
}

// AccountRPMCurrent 当前分钟桶的 RPM 计数；Redis 不可用返回 0。
func (a *App) AccountRPMCurrent(accountID int) int {
	if accountID <= 0 || a == nil || a.Redis == nil {
		return 0
	}
	v, err := a.Redis.Get(rpmKey(accountID, acctMinute()))
	if err != nil || v == "" {
		return 0
	}
	return atoiSafe(v)
}

// AccountTPMAdd 累加本分钟已消耗 token；Redis 不可用静默忽略。
func (a *App) AccountTPMAdd(accountID int, tokens int, limit *int) {
	if accountID <= 0 || tokens <= 0 || a == nil || a.Redis == nil {
		return
	}
	key := tpmKey(accountID, acctMinute())
	// INCRBY + EXPIRE 原子化，避免无 TTL 的僵死计数
	script := `
local c = redis.call('INCRBY', KEYS[1], ARGV[1])
if c == tonumber(ARGV[1]) or redis.call('TTL', KEYS[1]) < 0 then
  redis.call('EXPIRE', KEYS[1], ARGV[2])
end
return c
`
	_, _ = a.Redis.Do("EVAL", script, 1, a.Redis.Key(key), tokens, acctRateTTL)
}

// AccountTPMAllowed 只读判定本分钟 token 是否未超限（true=允许）。
func (a *App) AccountTPMAllowed(accountID int, limit *int) bool {
	if accountID <= 0 || limit == nil || *limit <= 0 || a == nil || a.Redis == nil {
		return true
	}
	cur := a.AccountTPMCurrent(accountID)
	return cur < *limit
}

// AccountTPMCurrent 当前分钟桶 TPM 计数；Redis 不可用返回 0。
func (a *App) AccountTPMCurrent(accountID int) int {
	if accountID <= 0 || a == nil || a.Redis == nil {
		return 0
	}
	v, err := a.Redis.Get(tpmKey(accountID, acctMinute()))
	if err != nil || v == "" {
		return 0
	}
	return atoiSafe(v)
}

// ChannelConcurrencyAcquire 占用渠道并发名额；limit<=0 不限（不计数）返回 true。
func (a *App) ChannelConcurrencyAcquire(channelID int, limit int, token string) bool {
	if channelID <= 0 || limit <= 0 {
		return true
	}
	if a == nil || a.Redis == nil {
		return true
	}
	if token == "" {
		token = acctAnonymousKey
	}
	v, err := a.Redis.Do("EVAL", concAcquireScript, 2,
		a.Redis.Key(concChKey(channelID)), a.Redis.Key(concChOwner(channelID)),
		limit, token, acctConcTTL)
	if err != nil {
		return true
	}
	n, _ := v.(int64)
	return n == 1
}

// ChannelConcurrencyRelease 释放渠道并发名额（校验 owner）。
func (a *App) ChannelConcurrencyRelease(channelID int, token string) {
	if channelID <= 0 || a == nil || a.Redis == nil {
		return
	}
	_, _ = a.Redis.Do("EVAL", concReleaseScript, 2,
		a.Redis.Key(concChKey(channelID)), a.Redis.Key(concChOwner(channelID)), token)
}
