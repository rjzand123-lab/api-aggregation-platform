// Package redisclient 实现零依赖的 Redis 客户端（RESP2 协议）。
//
// 为什么手写：本项目要求 0 外部依赖。PHP 侧用的是 phpredis 的
// 字符串/哈希/SCAN/TTL 这几类命令，RESP 协议是公开的文本协议，
// 手写可控且能精确对齐 prefix 行为（config.redis.prefix 必须与 PHP 一致，
// 否则主备站缓存会互相污染——知识库记录过这类事故）。
package redisclient

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"net"
	"strconv"
	"strings"
	"sync"
	"time"
)

// ErrNil Redis 返回 nil（键不存在）
var ErrNil = errors.New("redis: nil")

// Client 单连接
type Client struct {
	nc     net.Conn
	r      *bufio.Reader
	prefix string
	addr   string
	bad    bool
}

// Pool 连接池
type Pool struct {
	cfg  Config
	mu   sync.Mutex
	idle []*Client
	sem  chan struct{}

	// 熔断：Redis 故障时（进程卡死/网络分区）每个命令都要等满超时，
	// 而网关一次请求会调用十几次 Redis，累积能把请求拖到几十秒。
	// 连续失败达到阈值后短路一段时间，期间直接返回错误让调用方降级到 DB。
	failCount int
	openUntil time.Time
}

// Config 连接配置
type Config struct {
	Host     string
	Port     int
	Prefix   string
	Timeout  time.Duration
	PoolSize int
}

// Open 创建连接池
func Open(cfg Config) *Pool {
	if cfg.Timeout <= 0 {
		cfg.Timeout = 2 * time.Second
	}
	if cfg.PoolSize <= 0 {
		cfg.PoolSize = 8
	}
	return &Pool{cfg: cfg, sem: make(chan struct{}, cfg.PoolSize)}
}

// Close 关闭所有空闲连接
func (p *Pool) Close() {
	p.mu.Lock()
	idle := p.idle
	p.idle = nil
	p.mu.Unlock()
	for _, c := range idle {
		c.close()
	}
}

// BreakerThreshold 连续失败多少次后打开熔断
const BreakerThreshold = 2

// BreakerWindow 熔断持续时长
const BreakerWindow = 30 * time.Second

// ErrBreakerOpen 熔断打开
var ErrBreakerOpen = errors.New("redis: breaker open (recent failures)")

func (p *Pool) get() (*Client, error) {
	// 熔断期间直接失败：不尝试连接，让调用方立刻降级
	p.mu.Lock()
	if time.Now().Before(p.openUntil) {
		p.mu.Unlock()
		return nil, ErrBreakerOpen
	}
	p.mu.Unlock()

	select {
	case p.sem <- struct{}{}:
	case <-time.After(3 * time.Second):
		p.recordFailure() // 池耗尽通常意味着所有连接都卡住（Redis 假死）
		return nil, errors.New("redis: pool exhausted")
	}
	for {
		p.mu.Lock()
		if len(p.idle) == 0 {
			p.mu.Unlock()
			break
		}
		c := p.idle[len(p.idle)-1]
		p.idle = p.idle[:len(p.idle)-1]
		p.mu.Unlock()
		if c.bad {
			c.close()
			continue
		}
		return c, nil
	}
	c, err := p.dial()
	if err != nil {
		<-p.sem
		p.recordFailure() // 连接失败也要计入熔断（否则 Redis 完全不可达时熔断永不打开）
		return nil, err
	}
	return c, nil
}

func (p *Pool) put(c *Client) {
	if c == nil {
		return
	}
	if c.bad {
		c.close()
		p.recordFailure()
		<-p.sem
		return
	}
	p.recordSuccess()
	p.mu.Lock()
	p.idle = append(p.idle, c)
	p.mu.Unlock()
	<-p.sem
}

func (p *Pool) dial() (*Client, error) {
	addr := net.JoinHostPort(p.cfg.Host, strconv.Itoa(p.cfg.Port))
	nc, err := net.DialTimeout("tcp", addr, p.cfg.Timeout)
	if err != nil {
		return nil, err
	}
	return &Client{
		nc:     nc,
		r:      bufio.NewReaderSize(nc, 16*1024),
		prefix: p.cfg.Prefix,
		addr:   addr,
	}, nil
}

func (c *Client) close() {
	if c.nc != nil {
		_ = c.nc.Close()
		c.nc = nil
	}
}

// ---------------------------------------------------------------- 命令

// Do 执行任意命令，返回解析后的值：
// 简单字符串→string，整数→int64，批量→[]any，nil→ErrNil
func (p *Pool) Do(args ...any) (any, error) {
	c, err := p.get()
	if err != nil {
		return nil, err
	}
	v, err := c.do(args...)
	if err != nil && !errors.Is(err, ErrNil) {
		c.bad = true
	}
	p.put(c)
	return v, err
}

// DoPrefixed 对第一个 key 参数自动加前缀
func (p *Pool) DoPrefixed(args ...any) (any, error) {
	if len(args) < 2 {
		return nil, errors.New("redis: missing key")
	}
	args[1] = p.cfg.Prefix + fmt.Sprint(args[1])
	return p.Do(args...)
}

func (c *Client) do(args ...any) (any, error) {
	_ = c.nc.SetWriteDeadline(time.Now().Add(3 * time.Second))
	if err := writeCommand(c.nc, args...); err != nil {
		return nil, err
	}
	_ = c.nc.SetReadDeadline(time.Now().Add(3 * time.Second))
	return readReply(c.r)
}

// Get 读字符串；键不存在返回 ErrNil
func (p *Pool) Get(key string) (string, error) {
	v, err := p.DoPrefixed("GET", key)
	if err != nil {
		return "", err
	}
	s, _ := v.(string)
	return s, nil
}

// Set 写字符串
func (p *Pool) Set(key string, val any) error {
	_, err := p.DoPrefixed("SET", key, val)
	return err
}

// SetEX 带过期写字符串
func (p *Pool) SetEX(key string, ttl int, val any) error {
	_, err := p.DoPrefixed("SETEX", key, ttl, val)
	return err
}

// Del 删除键
func (p *Pool) Del(keys ...string) (int64, error) {
	args := make([]any, 0, len(keys)+1)
	args = append(args, "DEL")
	for _, k := range keys {
		args = append(args, p.cfg.Prefix+k)
	}
	v, err := p.Do(args...)
	if err != nil {
		return 0, err
	}
	n, _ := v.(int64)
	return n, nil
}

// TTL 剩余秒数（-1 无过期，-2 不存在）
func (p *Pool) TTL(key string) (int64, error) {
	v, err := p.DoPrefixed("TTL", key)
	if err != nil {
		return 0, err
	}
	n, _ := v.(int64)
	return n, nil
}

// Expire 设置过期秒数
func (p *Pool) Expire(key string, ttl int) (bool, error) {
	v, err := p.DoPrefixed("EXPIRE", key, ttl)
	if err != nil {
		return false, err
	}
	n, _ := v.(int64)
	return n == 1, nil
}

// Incr 自增
func (p *Pool) Incr(key string) (int64, error) {
	v, err := p.DoPrefixed("INCR", key)
	if err != nil {
		return 0, err
	}
	n, _ := v.(int64)
	return n, nil
}

// IncrBy 自增指定值
func (p *Pool) IncrBy(key string, delta int64) (int64, error) {
	v, err := p.DoPrefixed("INCRBY", key, delta)
	if err != nil {
		return 0, err
	}
	n, _ := v.(int64)
	return n, nil
}

// SetNX 仅当键不存在时写入，返回是否写入
func (p *Pool) SetNX(key string, val any) (bool, error) {
	v, err := p.DoPrefixed("SETNX", key, val)
	if err != nil {
		return false, err
	}
	n, _ := v.(int64)
	return n == 1, nil
}

// Ping 健康检查
func (p *Pool) Ping() error {
	_, err := p.Do("PING")
	return err
}

// Keys 按模式取键（注意：生产大库应优先用 Scan）
func (p *Pool) Keys(pattern string) ([]string, error) {
	v, err := p.DoPrefixed("KEYS", pattern)
	if err != nil {
		return nil, err
	}
	return toStringSlice(v), nil
}

// Scan 游标扫描，返回 [键, 新游标]
// 注意两点：
//  1. 游标必须作为字符串发送（Redis 不接受整数游标，会报 ERR invalid cursor）
//  2. SCAN 的第一个参数是游标不是键，不能用 DoPrefixed（会把前缀拼到游标上）
func (p *Pool) Scan(cursor uint64, pattern string, count int) ([]string, uint64, error) {
	// 模式需要带前缀，才能扫描到本实例命名空间下的键
	v, err := p.Do("SCAN", strconv.FormatUint(cursor, 10), "MATCH", p.cfg.Prefix+pattern, "COUNT", count)
	if err != nil {
		return nil, 0, err
	}
	arr, ok := v.([]any)
	if !ok || len(arr) != 2 {
		return nil, 0, errors.New("redis: bad SCAN reply")
	}
	cursorStr, _ := arr[0].(string)
	next, _ := strconv.ParseUint(cursorStr, 10, 64)
	keys := toStringSlice(arr[1])
	// SCAN 返回的键已含服务端前缀，去掉前缀以对齐 phpredis OPT_PREFIX 行为
	for i := range keys {
		keys[i] = strings.TrimPrefix(keys[i], p.cfg.Prefix)
	}
	return keys, next, nil
}

// ScanAll 扫描出全部匹配键
func (p *Pool) ScanAll(pattern string) ([]string, error) {
	var cursor uint64
	var out []string
	for {
		keys, next, err := p.Scan(cursor, pattern, 200)
		if err != nil {
			return out, err
		}
		out = append(out, keys...)
		if next == 0 {
			return out, nil
		}
		cursor = next
	}
}

// FlushDB 清空当前库（对应 PHP cache_clear('all')）
func (p *Pool) FlushDB() error {
	_, err := p.Do("FLUSHDB")
	return err
}

// HGetAll 读整个哈希
func (p *Pool) HGetAll(key string) (map[string]string, error) {
	v, err := p.DoPrefixed("HGETALL", key)
	if err != nil {
		return nil, err
	}
	arr, ok := v.([]any)
	if !ok {
		return map[string]string{}, nil
	}
	out := make(map[string]string, len(arr)/2)
	for i := 0; i+1 < len(arr); i += 2 {
		k, _ := arr[i].(string)
		val, _ := arr[i+1].(string)
		out[k] = val
	}
	return out, nil
}

// HSet 写哈希字段
func (p *Pool) HSet(key string, field string, val any) error {
	_, err := p.DoPrefixed("HSET", key, field, val)
	return err
}

// HIncrByFloat 哈希字段浮点自增（字段不存在时按 0 起算）
//
// delta 显式用 'f' 格式化而不是交给 writeCommand 的 'g'：
// 'g' 可能输出 1e+06 这类科学计数法，Redis 虽能解析，但键值在
// redis-cli 里查看时可读性差，排查用量统计时容易看错。
func (p *Pool) HIncrByFloat(key string, field string, delta float64) error {
	_, err := p.DoPrefixed("HINCRBYFLOAT", key, field,
		strconv.FormatFloat(delta, 'f', -1, 64))
	return err
}

// ---------------------------------------------------------------- RESP 编解码

func writeCommand(w io.Writer, args ...any) error {
	var sb strings.Builder
	sb.WriteString("*")
	sb.WriteString(strconv.Itoa(len(args)))
	sb.WriteString("\r\n")
	for _, a := range args {
		var s string
		switch x := a.(type) {
		case string:
			s = x
		case []byte:
			s = string(x)
		case int:
			s = strconv.Itoa(x)
		case int64:
			s = strconv.FormatInt(x, 10)
		case uint64:
			s = strconv.FormatUint(x, 10)
		case float64:
			s = strconv.FormatFloat(x, 'g', -1, 64)
		default:
			s = fmt.Sprint(x)
		}
		sb.WriteString("$")
		sb.WriteString(strconv.Itoa(len(s)))
		sb.WriteString("\r\n")
		sb.WriteString(s)
		sb.WriteString("\r\n")
	}
	_, err := io.WriteString(w, sb.String())
	return err
}

func readReply(r *bufio.Reader) (any, error) {
	line, err := readLine(r)
	if err != nil {
		return nil, err
	}
	if len(line) == 0 {
		return nil, errors.New("redis: empty reply")
	}
	switch line[0] {
	case '+':
		return string(line[1:]), nil
	case '-':
		msg := string(line[1:])
		if strings.HasPrefix(msg, "ERR") || strings.Contains(msg, "no such key") {
			return nil, errors.New("redis: " + msg)
		}
		return nil, errors.New("redis: " + msg)
	case ':':
		n, err := strconv.ParseInt(string(line[1:]), 10, 64)
		if err != nil {
			return nil, err
		}
		return n, nil
	case '$':
		n, err := strconv.Atoi(string(line[1:]))
		if err != nil {
			return nil, err
		}
		if n == -1 {
			return nil, ErrNil
		}
		buf := make([]byte, n+2)
		if _, err := io.ReadFull(r, buf); err != nil {
			return nil, err
		}
		return string(buf[:n]), nil
	case '*':
		n, err := strconv.Atoi(string(line[1:]))
		if err != nil {
			return nil, err
		}
		if n == -1 {
			return nil, ErrNil
		}
		arr := make([]any, 0, n)
		for i := 0; i < n; i++ {
			v, err := readReply(r)
			if err != nil {
				if errors.Is(err, ErrNil) {
					arr = append(arr, nil)
					continue
				}
				return nil, err
			}
			arr = append(arr, v)
		}
		return arr, nil
	default:
		return nil, fmt.Errorf("redis: unexpected reply %q", line)
	}
}

func readLine(r *bufio.Reader) ([]byte, error) {
	line, err := r.ReadBytes('\n')
	if err != nil {
		return nil, err
	}
	if len(line) >= 2 && line[len(line)-2] == '\r' {
		return line[:len(line)-2], nil
	}
	return line[:len(line)-1], nil
}

func toStringSlice(v any) []string {
	arr, ok := v.([]any)
	if !ok {
		return nil
	}
	out := make([]string, 0, len(arr))
	for _, x := range arr {
		if s, ok := x.(string); ok {
			out = append(out, s)
		}
	}
	return out
}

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
