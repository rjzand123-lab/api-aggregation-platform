// MySQL 连接池（零依赖手写）。
//
// 职责：维护一组 *Client 连接，供上层并发取用；提供探活、失效剔除与容量上限。
// 连接本身（握手/认证/查询）在 mydb.go，这里只管「借还 + 复用 + 上限」。
//
// 关联：mydb.go（协议实现）、../app/*.go（唯一调用方）。
package mydb

import (
	"errors"
	"sync"
	"sync/atomic"
	"time"
)

// Pool 连接池。用 channel 作信号量：满池时阻塞等待而不是立即报错，
// 避免并发高峰下（例如 20 个请求同时到达而池只有 16）直接 500。
type Pool struct {
	cfg  Config
	mu   sync.Mutex
	idle []*Conn
	sem  chan struct{} // 容量 = max
	max  int

	// stats 语句观察钩子（见 statshook.go）。未注册时是 typed nil，
	// 热路径上只有一次 atomic.Load + nil 判断。
	stats atomic.Value // StatsHook
}

// WaitTimeout 池满时等待空闲连接的最长时间
const WaitTimeout = 15 * time.Second

func (p *Pool) init() {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.sem == nil {
		p.sem = make(chan struct{}, p.max)
	}
}

// Close 关闭池内所有空闲连接
func (p *Pool) Close() {
	p.mu.Lock()
	idle := p.idle
	p.idle = nil
	p.mu.Unlock()
	for _, c := range idle {
		c.close()
	}
}

func (p *Pool) get() (*Conn, error) {
	p.init()
	// 取令牌（池满则等待）
	select {
	case p.sem <- struct{}{}:
	case <-time.After(WaitTimeout):
		return nil, errors.New("mydb: connection pool exhausted (wait timeout)")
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
	c, err := dial(p.cfg)
	if err != nil {
		<-p.sem // 归还令牌
		return nil, err
	}
	return c, nil
}

func (p *Pool) put(c *Conn) {
	if c == nil {
		return
	}
	if c.bad {
		c.close()
		<-p.sem
		return
	}
	p.mu.Lock()
	p.idle = append(p.idle, c)
	p.mu.Unlock()
	<-p.sem
}
