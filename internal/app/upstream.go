// 上游转发：请求组装、单次转发、流式接管、失败换源。
//
// 详细决策记录已移入知识库与提交说明。
package app

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

// isNoResponseTimeout 判断是否在拿到上游响应头之前发生超时。
// url.Error 会保留内层 net.Error / context.DeadlineExceeded，errors.As 可穿透脱敏包装。
func isNoResponseTimeout(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return true
	}
	var netErr net.Error
	return errors.As(err, &netErr) && netErr.Timeout()
}

// UpstreamRequest 组装好的上游请求
type UpstreamRequest struct {
	URL     string
	Headers []HeaderKV
	Payload []byte
	// A3 非 nil 表示走 Trae CN agent-v3 create_agent_task 通道，响应需翻译
	A3 *TraeA3Meta
}

// HeaderKV 请求头
type HeaderKV struct {
	Name  string
	Value string
}

// header 取请求头值
func (u *UpstreamRequest) header(name string) string {
	for _, h := range u.Headers {
		if strings.EqualFold(h.Name, name) {
			return h.Value
		}
	}
	return ""
}

// useTraeHeaderTimeout 只给 Trae 流式请求启用短响应头等待。
// 非流式可能等完整回答后才有响应头；其他渠道的首字/排队特征不同，不能共用 30s。
func useTraeHeaderTimeout(src map[string]any, stream bool) bool {
	return stream && strOf(src, "protocol") == "trae"
}

// allowTimeoutFailover 决定无响应超时后是否追加一轮换号。
// 生产按「Trae 流式」判定；测试可临时替换以验证换号行为，
// 因为伪造 trae 源需要真实凭据（Trae 是私有协议），无法在单测里构造。
var allowTimeoutFailover = useTraeHeaderTimeout

// newUpstreamClient 构造上游 HTTP 客户端（复用连接），不设 Client.Timeout：
// 总时长、首字节与空闲超时分别由请求 context 与 StreamBody 包装约束。
func newUpstreamClient() *http.Client {
	return &http.Client{
		Transport: &http.Transport{
			// 2026-12-19 审查修复：拨号时复检目标地址，防 DNS Rebinding 绕过 SSRF 白名单
			DialContext:         dialWithConnectTimeout(defaultUpstreamConnectTimeout),
			TLSClientConfig:     &tls.Config{MinVersion: tls.VersionTLS12},
			TLSHandshakeTimeout: defaultUpstreamConnectTimeout,
			// 连接池上限（缺陷 #10）：网关上游是少数几个 host（每源一个 base_url），
			// 并发远高于 10。PerHost=10 会让超出的空闲连接用完即关，并发回落再上升
			// 时反复重新 TCP+TLS 握手（流式请求期间连接被占、抖动更明显）。
			// 提到与 MaxIdleConns 同量级：host 数少，多留空闲连接内存代价可忽略。
			MaxIdleConns:          200,
			MaxIdleConnsPerHost:   100,
			IdleConnTimeout:       90 * time.Second,
			ExpectContinueTimeout: 1 * time.Second,
			// 不自动跟随重定向（与 CURLOPT_FOLLOWLOCATION=false 一致）
			DisableCompression: false,
		},
		// 禁止自动重定向：Go 默认跟随 10 次，这里显式拒绝
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}

// httpClient 非流式上游客户端；streamHTTPClient 供流式请求使用。
// 两者都不设 Client.Timeout 与 ResponseHeaderTimeout，按请求 context 派生分层超时。
var (
	httpClient       = newUpstreamClient()
	streamHTTPClient = newUpstreamClient()
)

// UpstreamResponse 上游响应
type UpstreamResponse struct {
	HTTP       int
	Body       []byte
	RetryAfter int
	Location   string
	Header     http.Header
	// StreamBody 非 nil 表示流式响应，调用方负责读取并关闭
	StreamBody io.ReadCloser
	Err        error
	Duration   time.Duration
	// cancel 流式结束后必须调用以释放连接
	cancel context.CancelFunc
}

// ---- 合并自 upstream_part2.go ----

// 本文件由 upstream.go 按职责拆分而来（原文件超 200 行硬上限）。

// BuildRequest 组装上游请求：清洗内部键后按协议查注册表分派。
// 协议清单与处理器见 upstream_protocol_registry.go。
func (a *App) BuildRequest(src map[string]any, upstreamKey string, body map[string]any, stream bool) (*UpstreamRequest, error) {
	// 剔除网关内部私有键，防止随 payload 泄漏到上游。
	// 详细决策记录已移入知识库与提交说明。
	StripTrimCtx(body)
	StripThinkPolicy(body)
	baseURL := strings.TrimRight(strOf(src, "base_url"), "/")
	protocol := strings.ToLower(strings.TrimSpace(strOf(src, "protocol")))
	if protocol == "" {
		protocol = "openai"
	}
	handler, ok := upstreamBuildHandlers[protocol]
	if !ok {
		return nil, fmt.Errorf("upstream: protocol %q 暂未在 Go 侧实现（该渠道仍需使用 PHP 版本）", protocol)
	}
	return handler(a, baseURL, upstreamKey, src, body, stream)
}

// UpstreamNormalizeOpenAIBody 通用 OpenAI 兼容源请求体归一
//
// 只做轻量清洗：去掉 assistant 的 reasoning_content、把 assistant 的 null content 改空串。
// 不预先把 developer 改写为 system——支持 developer 的上游能正确接收，不支持的由 400 兜底重试处理。
func (a *App) UpstreamNormalizeOpenAIBody(body map[string]any) map[string]any {
	out := copyMap(body)
	msgs, ok := out["messages"].([]any)
	if !ok {
		return out
	}
	cleaned := make([]any, 0, len(msgs))
	for _, m := range msgs {
		mm, ok := m.(map[string]any)
		if !ok {
			cleaned = append(cleaned, m)
			continue
		}
		if _, has := mm["reasoning_content"]; has {
			a.qualityStrippedCount++
			delete(mm, "reasoning_content")
		}
		if role, _ := mm["role"].(string); role == "assistant" {
			if c, ok := mm["content"]; !ok || c == nil {
				mm["content"] = ""
			}
		}
		cleaned = append(cleaned, mm)
	}
	out["messages"] = cleaned
	return out
}

// mergeExtraHeaders 合并源自定义请求头
// 详细决策记录已移入知识库与提交说明。
func mergeExtraHeaders(headers []HeaderKV, extraJSON string) []HeaderKV {
	extra := jsonMap(extraJSON)
	for k, v := range extra {
		if k == "" {
			continue
		}
		if why := extraHeaderRejectReason(k, v); why != "" {
			warnForbiddenExtraHeader(k, why)
			continue
		}
		headers = append(headers, HeaderKV{k, v})
	}
	return headers
}

// ---- 合并自 upstream_part3.go ----

// 本文件由 upstream.go 按职责拆分而来（原文件超 200 行硬上限）。

// StripNullFields 剔除请求体里值为 null 的顶层字段（发上游前的最后一道兜底）
// 详细决策记录已移入知识库与提交说明。
func StripNullFields(body map[string]any) map[string]any {
	if body == nil {
		return body
	}
	for k, v := range body {
		if v == nil {
			delete(body, k)
		}
	}
	return body
}

// encodeJSON 序列化 JSON
//
// 关键：PHP 的 json_encode 遇到非法 UTF-8 会返回 false，旧代码 (string)false = 空串，
// 导致实际发出空 body、上游回 400（知识库记录过「同样的聊天有的过有的 400」）。
// 这里必须保证：要么得到合法 JSON，要么明确报错，绝不静默发空 body。
func encodeJSON(v any) ([]byte, error) {
	b, err := json.Marshal(v)
	if err != nil {
		return nil, fmt.Errorf("upstream: JSON 编码失败（可能含非法 UTF-8）: %w", err)
	}
	if len(b) == 0 {
		return nil, fmt.Errorf("upstream: JSON 编码结果为空")
	}
	return b, nil
}

// ForwardOnce 单次转发上游（不含换源/换号逻辑）
func (a *App) ForwardOnce(src map[string]any, up *UpstreamRequest, stream bool) *UpstreamResponse {
	return a.ForwardOnceCtx(context.Background(), src, up, stream)
}

// ForwardOnceCtx 带父 context 的单次转发（客户端断开时可及时释放上游连接）。
// 分层超时：总时长由 context 派生，首字节用计时守卫，建连由 DialContext 约束。
func (a *App) ForwardOnceCtx(parent context.Context, src map[string]any, up *UpstreamRequest, stream bool) *UpstreamResponse {
	start := time.Now()
	res := &UpstreamResponse{}

	// 防御：context.WithTimeout 的 parent 为 nil 会 panic
	// （"cannot create context from nil parent"），而调度器 goroutine 没有 recover，
	// 一个 nil 就能让整个网关进程退出。入口处兜底成 Background，
	// 让误传 nil 退化成「没有父级取消」而不是崩溃。
	if parent == nil {
		parent = context.Background()
	}
	tk := a.upstreamTimeouts(src, stream)
	totalCtx, totalCancel := context.WithTimeout(parent, tk.Total)
	attemptCtx, attemptCancel := context.WithCancel(totalCtx)
	cancelAll := func() { attemptCancel(); totalCancel() }

	req, err := http.NewRequestWithContext(attemptCtx, http.MethodPost, up.URL, bytes.NewReader(up.Payload))
	if err != nil {
		cancelAll()
		// 脱敏：URL 可能带凭据（如豆包 msToken），构造错误也会拼出带 query 的文本。
		res.Err = redactURLError(err)
		return res
	}
	for _, h := range up.Headers {
		if strings.EqualFold(h.Name, "User-Agent") {
			// 空 UA 是「故意不加 UA」而非「缺省」：Go 若看到 UA 头存在但为空，
			// 仍会在发送时补成 Go-http-client/1.1，必须显式置空才生效。
			req.Header.Set("User-Agent", h.Value)
			if h.Value == "" {
				req.Header["User-Agent"] = []string{""}
			}
			continue
		}
		req.Header.Set(h.Name, h.Value)
	}

	client := a.upstreamClientFor(src, stream, tk.Connect)
	guard := newHeaderWaitGuard(tk.FirstByte, attemptCancel)
	resp, err := client.Do(req)
	headerTimedOut := guard.finish()
	res.Duration = time.Since(start)
	if err != nil || headerTimedOut {
		cancelAll()
		if resp != nil {
			resp.Body.Close()
		}
		// 脱敏：client.Do 失败返回 *url.Error，其文本含完整 URL 与 query。
		// 上游若把凭据（豆包 msToken 等）拼进 query，这里不清掉就会随
		// res.Err.Error() → request_logs.error_message → 用户日志页外泄。
		res.Err = classifyForwardError(err, headerTimedOut, totalCtx, tk)
		return res
	}
	res.HTTP = resp.StatusCode
	res.Header = resp.Header
	res.RetryAfter = parseRetryAfter(resp.Header.Get("Retry-After"))
	res.Location = resp.Header.Get("Location")

	if stream && resp.StatusCode >= 200 && resp.StatusCode < 300 {
		// 流式：Body 交给调用方，包层负责空闲断流、总时长归一与关闭时取消 context。
		// 只关 Body 不取消 context，http.Transport 不会回收这条到上游的连接
		// （实测：10 次流式后 10 个 :443 连接常驻，fd 从 42 涨到 52 且不回落）。
		body := newStallReader(resp.Body, tk.StreamIdle)
		res.StreamBody = &cancelOnClose{
			ReadCloser: newTotalTimeoutReader(body, totalCtx, tk.Total),
			cancel:     cancelAll,
		}
		res.cancel = cancelAll
		return res
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 32<<20))
	resp.Body.Close()
	if err != nil && totalCtx.Err() == context.DeadlineExceeded {
		err = &UpstreamTimeoutError{Stage: TimeoutStageTotal, Limit: tk.Total, Err: err}
	}
	cancelAll()
	if err != nil {
		res.Err = err
		return res
	}
	res.Body = body
	return res
}

// upstreamClientFor 选择本次请求的客户端：流式/非流式基础客户端按建连超时克隆，
// 账号级专属出口优先，其次源级全局代理。
func (a *App) upstreamClientFor(src map[string]any, stream bool, connect time.Duration) *http.Client {
	base := httpClient
	if stream {
		base = streamHTTPClient
	}
	client := clientWithConnectTimeout(base, connect)
	traeHeader := useTraeHeaderTimeout(src, stream)
	if c, ok := a.accountProxyClient(src, traeHeader); ok {
		return c
	}
	if boolOf(src, "use_proxy") {
		if c, ok := a.proxyHTTPClient(traeHeader); ok {
			return c
		}
	}
	return client
}

// classifyForwardError 把请求阶段错误归到分层超时；父 context 取消保持原样透传。
func classifyForwardError(err error, headerTimedOut bool, totalCtx context.Context, tk UpstreamTimeouts) error {
	if headerTimedOut {
		return &UpstreamTimeoutError{Stage: TimeoutStageFirstByte, Limit: tk.FirstByte}
	}
	redacted := redactURLError(err)
	if redacted == nil {
		return nil
	}
	var te *UpstreamTimeoutError
	if errors.As(redacted, &te) {
		return redacted
	}
	if totalCtx.Err() == context.DeadlineExceeded {
		return &UpstreamTimeoutError{Stage: TimeoutStageTotal, Limit: tk.Total, Err: redacted}
	}
	return redacted
}

// parseRetryAfter 解析 Retry-After（秒或 HTTP 日期）
func parseRetryAfter(v string) int {
	v = strings.TrimSpace(v)
	if v == "" {
		return 0
	}
	if n, err := strconv.Atoi(v); err == nil {
		return n
	}
	if t, err := http.ParseTime(v); err == nil {
		d := int(time.Until(t).Seconds())
		if d > 0 {
			return d
		}
	}
	return 0
}

// 代理客户端缓存（缺陷 #5）：按代理 URL 与建连超时复用 *http.Client / Transport。
// 详细决策记录已移入知识库与提交说明。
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
	return a.proxyClientForURL(proxyURL, headerTimeout)
}

// proxyClientForURL 按指定代理地址构造/复用 HTTP 客户端。
// headerTimeout 参数保留兼容；首字节已改由请求 context 统一约束，不再切换 Transport。
func (a *App) proxyClientForURL(proxyURL string, _ bool) (*http.Client, bool) {
	if proxyURL == "" {
		return nil, false
	}
	connect := a.timeoutDuration(TimeoutConnectKey, defaultUpstreamConnectTimeout)
	cacheKey := proxyURL + "|" + connect.String()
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
	tr.DialContext = dialWithConnectTimeout(connect)
	tr.TLSHandshakeTimeout = connect
	tr.ResponseHeaderTimeout = 0
	nc := &http.Client{Transport: tr, CheckRedirect: httpClient.CheckRedirect}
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
