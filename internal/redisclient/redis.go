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
	"net"
	"strconv"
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

	// 非阻塞快路径（缺陷 #6）：正常负载走这里，零计时器分配；
	// 只有池满才进入带计时器的慢路径，且命中时 Stop 掉计时器。
	select {
	case p.sem <- struct{}{}:
	default:
		t := time.NewTimer(3 * time.Second)
		select {
		case p.sem <- struct{}{}:
			t.Stop()
		case <-t.C:
			p.recordFailure() // 池耗尽通常意味着所有连接都卡住（Redis 假死）
			return nil, errors.New("redis: pool exhausted")
		}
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
