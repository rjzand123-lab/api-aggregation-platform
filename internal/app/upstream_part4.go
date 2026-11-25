// 本文件由 upstream.go 按职责拆分而来（原文件超 200 行硬上限）。
package app

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

func (s *stallReader) Read(p []byte) (int, error) {
	if s.rd == nil {
		s.rd = time.AfterFunc(s.timeout, func() {
			s.rc.Close()
		})
	} else {
		s.rd.Reset(s.timeout)
	}
	n, err := s.rc.Read(p)
	if s.rd != nil {
		s.rd.Stop()
	}
	if err != nil && err != io.EOF {
		if strings.Contains(err.Error(), "use of closed") {
			return n, fmt.Errorf("upstream: 连续 %s 未收到数据，判定停滞并断开", s.timeout)
		}
	}
	return n, err
}

func (s *stallReader) Close() error {
	if s.rd != nil {
		s.rd.Stop()
	}
	return s.rc.Close()
}

// proxyHTTPClient 走全局代理的 HTTP 客户端（源开启 use_proxy 时）
// 代理配置读 settings.proxy / config.proxy
func (a *App) proxyHTTPClient() (*http.Client, bool) {
	raw := a.SettingGet("proxy", "")
	proxyURL := ""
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
				proxyURL = fmt.Sprintf("%s://%s:%d", scheme, host, port)
			}
		}
	}
	if proxyURL == "" && a.Cfg.Proxy.Host != "" && a.Cfg.Proxy.Port > 0 {
		scheme := "http"
		if a.Cfg.Proxy.Type == "socks5" {
			scheme = "socks5"
		}
		proxyURL = fmt.Sprintf("%s://%s:%d", scheme, a.Cfg.Proxy.Host, a.Cfg.Proxy.Port)
	}
	if proxyURL == "" {
		return nil, false
	}
	u, err := url.Parse(proxyURL)
	if err != nil {
		return nil, false
	}
	tr := httpClient.Transport.(*http.Transport).Clone()
	tr.Proxy = http.ProxyURL(u)
	return &http.Client{Timeout: 180 * time.Second, Transport: tr, CheckRedirect: httpClient.CheckRedirect}, true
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
