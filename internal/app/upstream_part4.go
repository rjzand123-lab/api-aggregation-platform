// 本文件由 upstream.go 按职责拆分而来（原文件超 200 行硬上限）。
package app

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sync"
	"time"
)

// arm 启动/重置停滞定时器（调用前不持锁）
func (s *stallReader) arm() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.rd == nil {
		s.rd = time.AfterFunc(s.timeout, s.onStall)
		return
	}
	s.rd.Reset(s.timeout)
}

// onStall 定时器触发：置位 fired 并关掉底层 Body，让阻塞中的 Read 立刻返回。
//
// 先置位再关闭：Read 返回后读到的一定是「已触发」这个事实，
// 不依赖底层返回的错误文本是什么形状。
func (s *stallReader) onStall() {
	s.mu.Lock()
	s.fired = true
	s.mu.Unlock()
	_ = s.rc.Close()
}

func (s *stallReader) Read(p []byte) (int, error) {
	s.arm()
	n, err := s.rc.Read(p)

	s.mu.Lock()
	if s.rd != nil {
		s.rd.Stop()
	}
	fired := s.fired
	s.mu.Unlock()

	// 只有「确实被定时器掐断」且读也失败时才改写成停滞错误：
	// 定时器与数据到齐可能擦肩而过，那时读是成功的（n>0, err=nil），
	// 把这段数据丢掉比误报停滞更糟。
	if fired && err != nil {
		return n, fmt.Errorf("upstream: 连续 %s 未收到数据，判定停滞并断开", s.timeout)
	}
	return n, err
}

func (s *stallReader) Close() error {
	s.mu.Lock()
	if s.rd != nil {
		s.rd.Stop()
	}
	s.mu.Unlock()
	return s.rc.Close()
}

// 代理客户端缓存（缺陷 #5）：按代理 URL + 是否流式复用 *http.Client / Transport。
//
// 早期每次请求都 Transport.Clone() 新建一个全新 Transport：没有任何空闲连接，
// 每请求都要重新 TCP + TLS 握手两段，proxied 源完全丧失 keep-alive。
// 现在按 scheme://host:port 缓存，命中直接复用（连接池/keep-alive 恢复）。
// 代理配置变更时由 saveProxyJSON 调 resetProxyClients 清空。
var (
	proxyClientMu sync.RWMutex
	proxyClients  = map[string]*http.Client{}
)

// proxyHTTPClient 走全局代理的 HTTP 客户端（源开启 use_proxy 时）
// 代理配置读 settings.proxy / config.proxy
func (a *App) proxyHTTPClient(headerTimeout bool) (*http.Client, bool) {
	proxyURL := a.proxyURL()
	if proxyURL == "" {
		return nil, false
	}
	cacheKey := proxyURL
	if headerTimeout {
		cacheKey += "|trae-head30"
	}
	// 命中缓存直接返回（最常见路径）
	proxyClientMu.RLock()
	c, ok := proxyClients[cacheKey]
	proxyClientMu.RUnlock()
	if ok {
		return c, true
	}
	u, err := url.Parse(proxyURL)
	if err != nil {
		return nil, false
	}
	tr := httpClient.Transport.(*http.Transport).Clone()
	tr.Proxy = http.ProxyURL(u)
	if headerTimeout {
		tr.ResponseHeaderTimeout = upstreamResponseHeaderTimeout
	}
	nc := &http.Client{Timeout: upstreamTotalTimeout, Transport: tr, CheckRedirect: httpClient.CheckRedirect}
	// 双检：并发首个请求可能已建好同键客户端，避免重复建 Transport
	proxyClientMu.Lock()
	if existed, ok := proxyClients[cacheKey]; ok {
		proxyClientMu.Unlock()
		return existed, true
	}
	proxyClients[cacheKey] = nc
	proxyClientMu.Unlock()
	return nc, true
}

// proxyURL 由 settings.proxy / config.proxy 解析出代理地址；无代理返回空串。
//
// 结果按 5s 缓存（键 proxy:resolved）：否则每个转发请求都要 json.Unmarshal
// 一次 settings.proxy（缺陷 #5 顺带提到的那次解析）。代理配置变更时由
// saveProxyJSON 一并失效。
func (a *App) proxyURL() string {
	if a.l1 != nil {
		if v, ok := a.l1.get("proxy:resolved"); ok {
			if s, ok := v.(string); ok {
				return s
			}
		}
	}
	u := a.resolveProxyURL()
	if a.l1 != nil {
		a.l1.set("proxy:resolved", u, 5*time.Second)
	}
	return u
}

// resolveProxyURL 真正的解析逻辑（见 proxyURL 的缓存包装）。
func (a *App) resolveProxyURL() string {
	raw := a.SettingGet("proxy", "")
	if raw != "" {
		var m map[string]any
		if json.Unmarshal([]byte(raw), &m) == nil {
			mode := strOf(m, "mode")
			host := strOf(m, "host")
			port := intOf(m, "port")
			ptype := strOf(m, "type")
			if mode == "mihomo" && port > 0 {
				// mihomo 本地混合端口
				host = "127.0.0.1"
			}
			if host != "" && port > 0 {
				scheme := "http"
				if ptype == "socks5" {
					scheme = "socks5"
				}
				return fmt.Sprintf("%s://%s:%d", scheme, host, port)
			}
		}
	}
	if a.Cfg.Proxy.Host != "" && a.Cfg.Proxy.Port > 0 {
		scheme := "http"
		if a.Cfg.Proxy.Type == "socks5" {
			scheme = "socks5"
		}
		return fmt.Sprintf("%s://%s:%d", scheme, a.Cfg.Proxy.Host, a.Cfg.Proxy.Port)
	}
	return ""
}

// resetProxyClients 代理配置变更时清空客户端缓存（旧 client 及其空闲连接一并丢弃）。
func resetProxyClients() {
	proxyClientMu.Lock()
	proxyClients = map[string]*http.Client{}
	proxyClientMu.Unlock()
}

func boolOf(m map[string]any, key string) bool {
	v, ok := m[key]
	if !ok || v == nil {
		return false
	}
	switch x := v.(type) {
	case int64:
		return x != 0
	case string:
		return x == "1" || x == "true"
	case bool:
		return x
	}
	return false
}

// cancelOnClose 关闭 Body 时同时取消 context，让 Transport 回收连接
type cancelOnClose struct {
	io.ReadCloser
	cancel context.CancelFunc
}

func (c *cancelOnClose) Close() error {
	err := c.ReadCloser.Close()
	if c.cancel != nil {
		c.cancel()
		c.cancel = nil
	}
	return err
}
