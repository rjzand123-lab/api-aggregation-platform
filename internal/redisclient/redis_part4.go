// 本文件由 redis.go 按职责拆分而来（原文件超 200 行硬上限）。
package redisclient

import (
	"time"
)

// recordFailure 记录一次失败，达到阈值则打开熔断
func (p *Pool) recordFailure() {
	p.mu.Lock()
	p.failCount++
	if p.failCount >= BreakerThreshold {
		p.openUntil = time.Now().Add(BreakerWindow)
		p.failCount = 0
	}
	p.mu.Unlock()
}

// recordSuccess 成功即清零失败计数
func (p *Pool) recordSuccess() {
	p.mu.Lock()
	p.failCount = 0
	p.mu.Unlock()
}

// BreakerOpen 熔断是否打开（供调用方判断降级）
func (p *Pool) BreakerOpen() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return time.Now().Before(p.openUntil)
}

// IncrWithTTL 原子地 INCR 并在首次写入时设置 TTL，返回计数
//
// 为什么必须原子：早期实现是「INCR 之后再 EXPIRE」两条命令，
// 若在两者之间进程崩溃、Redis 断连或客户端超时，键会以 TTL=-1 永久存在。
// 而计数一旦超过上限（60），source_rate_limited 会永远为 true，
// 该源就永久不可用——线上实测出现过 count=128、TTL=-1 的僵死键，
// 表现为「某个模型突然一直 503」且重启服务无效（状态在 Redis 里）。
//
// 用 Lua 脚本把两步合成一个原子操作，Redis 保证脚本执行期间不会被打断。
const incrWithTTLScript = `
local c = redis.call('INCR', KEYS[1])
if c == 1 then
  redis.call('EXPIRE', KEYS[1], ARGV[1])
end
return c
`

// IncrWithTTL 原子计数并保证有 TTL
//
// 注意不能用 DoPrefixed：它会给 args[1] 加前缀，而 EVAL 的 args[1] 是脚本内容，
// 加了前缀就变成 "aiapi:local c = redis.call..." → Lua 编译报错
// （实测 "Error compiling script: '<name>' expected near 'local'"）。
// 这里手动给 KEYS[1] 加前缀，脚本本身保持原样。
func (p *Pool) IncrWithTTL(key string, ttlSeconds int) (int64, error) {
	v, err := p.Do("EVAL", incrWithTTLScript, 1, p.cfg.Prefix+key, ttlSeconds)
	if err != nil {
		return 0, err
	}
	n, _ := v.(int64)
	return n, nil
}

// incrWithTTLResetScript 每次 INCR 都**重置** TTL
//
// 与 incrWithTTLScript 的区别只在「TTL 是否续期」：
//   - incrWithTTLScript：只首次设 TTL（适合「固定窗口内累计计数」，如每分钟限流，
//     窗口从第一次请求开始算 60 秒，后续请求不应延长窗口）
//   - 本脚本：每次都重置 TTL（适合「状态存活期 = 本次冷却时长」，
//     每次失败都把寿命续到新冷却结束，冷却到期计数必然归零）
const incrWithTTLResetScript = `
local c = redis.call('INCR', KEYS[1])
redis.call('EXPIRE', KEYS[1], ARGV[1])
return c
`

// IncrWithTTLReset 原子计数并把 TTL 重置为 ttlSeconds，返回计数
//
// 用于「计数键的生命周期必须等于本次冷却时长」的场景（源级冷却退避阶梯）：
// 冷却多久，计数就活多久，冷却一到期计数自动归零，不会跨窗口累积。
func (p *Pool) IncrWithTTLReset(key string, ttlSeconds int) (int64, error) {
	if ttlSeconds < 1 {
		ttlSeconds = 1
	}
	v, err := p.Do("EVAL", incrWithTTLResetScript, 1, p.cfg.Prefix+key, ttlSeconds)
	if err != nil {
		return 0, err
	}
	n, _ := v.(int64)
	return n, nil
}

// SetNXEx 原子地设置键（不存在时才写）并带 TTL
//
// 用于并发续期锁：AWS 每次 refresh 可能轮换 refreshToken，
// 并发续期会把旧 token 用废，必须原子抢锁。
// 用 Lua 保证「判断存在 + 写入 + 设 TTL」不被打断（避免崩溃后留下无 TTL 的僵死锁）。
const setNxExScript = `
if redis.call('EXISTS', KEYS[1]) == 0 then
  redis.call('SET', KEYS[1], ARGV[1], 'EX', ARGV[2])
  return 1
end
return 0
`

// SetNXEx 仅当键不存在时写入，并设置过期秒数
//
// 2026-11-23 修复：此前用 DoPrefixed 调 EVAL，而 DoPrefixed 会把 **args[1]**
// 加上前缀——EVAL 的 args[1] 是 Lua 脚本本身，不是 key！
// 结果是脚本被改成 "aiapi:local c = redis.call(...)"，Lua 直接编译失败，
// 本函数永远返回 (false, err)。调用方（kiro 的 refresh 锁、密钥独占租约）
// 因此全部失效：锁永远抢不到，独占永远认为「已被占用」。
//
// 正确写法与 IncrWithTTL/IncrWithTTLReset 一致：用 Do 直发，
// 手动给 KEYS[1] 加前缀，脚本保持原样。
func (p *Pool) SetNXEx(key string, val any, ttlSeconds int) (bool, error) {
	if ttlSeconds < 1 {
		ttlSeconds = 1
	}
	v, err := p.Do("EVAL", setNxExScript, 1, p.cfg.Prefix+key, val, ttlSeconds)
	if err != nil {
		return false, err
	}
	n, _ := v.(int64)
	return n == 1, nil
}
