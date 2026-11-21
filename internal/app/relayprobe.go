// 渠道可达性探测（对应 PHP common/relay-probe.php）。
//
// 探测策略：**先直连，失败且配了全局代理时再经代理试一次**。
// 原因（PHP 侧实测结论）：国内渠道直连更快更稳，绕代理反而可能超时；
// 境外渠道直连必超时，必须经代理才能判断业务上是否可用。
// 单看直连会把境外渠道误报成「不可达」，而实际请求走代理是通的。
// 因此返回结果带 via 字段，告诉前端这次是直连还是代理成功。
package app

import (
	"encoding/json"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// RelayProbeTTL 探测结果缓存时长（秒）
const RelayProbeTTL = 300

// RelayProbeResult 探测结果
type RelayProbeResult struct {
	State     string `json:"state"`
	HTTP      int    `json:"http"`
	MS        int    `json:"ms"`
	CheckedAt int64  `json:"checked_at"`
	Via       string `json:"via"`
}

// RelayProbeCache 读探测缓存；不存在、损坏或超 TTL 一律 unknown
func (a *App) RelayProbeCache(id string) RelayProbeResult {
	unknown := RelayProbeResult{State: "unknown"}
	raw := a.SettingGet("relay_probe_"+id, "")
	if raw == "" {
		return unknown
	}
	var j RelayProbeResult
	if json.Unmarshal([]byte(raw), &j) != nil {
		return unknown
	}
	if j.CheckedAt <= 0 || a.Now().Unix()-j.CheckedAt > RelayProbeTTL {
		return unknown
	}
	if j.State != "ok" && j.State != "fail" {
		return unknown
	}
	return j
}

// relayProbeOnce 单次探测：HEAD 到 host（3 秒、不跟随重定向）
//
// 拿到任意 HTTP 状态即视为可达（4xx/5xx 也说明网络通、服务在）。
func relayProbeOnce(rawURL string, proxy *ProxyConfig) RelayProbeResult {
	res := RelayProbeResult{State: "fail", CheckedAt: time.Now().Unix()}
	u, err := url.Parse(rawURL)
	if err != nil || u.Hostname() == "" {
		return res
	}
	host := strings.ToLower(u.Hostname())
	scheme := strings.ToLower(u.Scheme)
	if scheme == "" {
		scheme = "https"
	}
	port := u.Port()
	if port == "" {
		if scheme == "http" {
			port = "80"
		} else {
			port = "443"
		}
	}
	target := scheme + "://" + host + ":" + port + "/"

	transport := &http.Transport{
		DialContext:           (&net.Dialer{Timeout: 3 * time.Second}).DialContext,
		TLSHandshakeTimeout:   3 * time.Second,
		ResponseHeaderTimeout: 3 * time.Second,
	}
	res.Via = "direct"
	if proxy != nil && proxy.Host != "" {
		pu := &url.URL{Scheme: "http"}
		if proxy.Type != "" {
			pu.Scheme = proxy.Type
		}
		if proxy.User != "" {
			pu.User = url.UserPassword(proxy.User, proxy.Pass)
		}
		pu.Host = net.JoinHostPort(proxy.Host, strconv.Itoa(proxy.Port))
		transport.Proxy = http.ProxyURL(pu)
		res.Via = "proxy"
	}

	client := &http.Client{
		Timeout:   3 * time.Second,
		Transport: transport,
		// 不跟随重定向：拿到 3xx 本身也说明可达
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	start := time.Now()
	req, err := http.NewRequest(http.MethodHead, target, nil)
	if err != nil {
		res.MS = int(time.Since(start).Milliseconds())
		return res
	}
	req.Header.Set("User-Agent", "Mozilla/5.0 (compatible; RelayStatusProbe/1.0)")
	resp, derr := client.Do(req)
	res.MS = int(time.Since(start).Milliseconds())
	if derr != nil {
		return res
	}
	defer resp.Body.Close()
	res.HTTP = resp.StatusCode
	if resp.StatusCode > 0 {
		res.State = "ok"
	}
	return res
}

// RelayProbeHost 探测某渠道上游域名：直连优先，失败且配了全局代理时再经代理试一次
func (a *App) RelayProbeHost(rawURL string) RelayProbeResult {
	r := relayProbeOnce(rawURL, nil)
	if r.State == "ok" {
		return r
	}
	// 取全局代理配置（manual 模式且配了 host 才用）
	cfgMap := a.ProxyGet()
	mode := strOf(cfgMap, "mode")
	host := strOf(cfgMap, "host")
	if mode != "mihomo" && host != "" {
		px := &ProxyConfig{
			Type: strOf(cfgMap, "type"),
			Host: host,
			Port: intOf(cfgMap, "port"),
			User: strOf(cfgMap, "user"),
			Pass: strOf(cfgMap, "pass"),
		}
		if r2 := relayProbeOnce(rawURL, px); r2.State == "ok" {
			return r2
		}
	}
	return r
}
