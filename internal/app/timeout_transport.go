// 上游传输层超时：可配建连拨号、按配置复用客户端与首字节计时守卫。
package app

import (
	"context"
	"errors"
	"net"
	"net/http"
	"sync"
	"time"
)

// upstreamDialContext 上游拨号入口；单测可替换为模拟慢建连。
var upstreamDialContext = guardedDialContext

// dialWithConnectTimeout 用 timeout.connect 约束拨号，父 ctx 取消优先于建连超时。
func dialWithConnectTimeout(timeout time.Duration) func(ctx context.Context, network, addr string) (net.Conn, error) {
	if timeout <= 0 {
		return upstreamDialContext
	}
	return func(ctx context.Context, network, addr string) (net.Conn, error) {
		dctx, cancel := context.WithTimeout(ctx, timeout)
		defer cancel()
		conn, err := upstreamDialContext(dctx, network, addr)
		if err != nil && ctx.Err() == nil && errors.Is(dctx.Err(), context.DeadlineExceeded) {
			return nil, &UpstreamTimeoutError{Stage: TimeoutStageConnect, Limit: timeout, Err: err}
		}
		return conn, err
	}
}

// connectClientKey 按基础客户端与建连超时区分缓存键。
type connectClientKey struct {
	base    *http.Client
	connect time.Duration
}

var (
	connectClientMu  sync.Mutex
	connectClientMap = map[connectClientKey]*http.Client{}
)

// clientWithConnectTimeout 返回应用了建连超时的客户端；默认值直接复用 base。
func clientWithConnectTimeout(base *http.Client, connect time.Duration) *http.Client {
	tr, ok := base.Transport.(*http.Transport)
	if !ok || connect <= 0 || connect == defaultUpstreamConnectTimeout {
		return base
	}
	key := connectClientKey{base: base, connect: connect}
	connectClientMu.Lock()
	defer connectClientMu.Unlock()
	if c, ok := connectClientMap[key]; ok {
		return c
	}
	clone := tr.Clone()
	clone.DialContext = dialWithConnectTimeout(connect)
	clone.TLSHandshakeTimeout = connect
	c := &http.Client{Transport: clone, CheckRedirect: base.CheckRedirect}
	connectClientMap[key] = c
	return c
}

// headerWaitGuard 首字节计时器：响应头到达即停表，不取消已返回的流式响应体。
type headerWaitGuard struct {
	mu    sync.Mutex
	done  bool
	fired bool
	timer *time.Timer
}

// newHeaderWaitGuard 启动计时；到点调用 cancel 中断尚未返回响应头的请求。
func newHeaderWaitGuard(timeout time.Duration, cancel context.CancelFunc) *headerWaitGuard {
	g := &headerWaitGuard{}
	g.timer = time.AfterFunc(timeout, func() {
		g.mu.Lock()
		if g.done {
			g.mu.Unlock()
			return
		}
		g.fired = true
		g.mu.Unlock()
		cancel()
	})
	return g
}

// finish 响应头返回后停表，并返回计时器是否已触发超时。
func (g *headerWaitGuard) finish() bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.done = true
	if g.timer != nil {
		g.timer.Stop()
	}
	return g.fired
}
