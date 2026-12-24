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

// HTTPClient 上游 HTTP 客户端（复用连接）
//
// 详细决策记录已移入知识库与提交说明。
const (
	upstreamTotalTimeout          = 180 * time.Second
	upstreamResponseHeaderTimeout = 30 * time.Second
)

// useTraeHeaderTimeout 只给 Trae 流式请求启用短响应头等待。
// 非流式可能等完整回答后才有响应头；其他渠道的首字/排队特征不同，不能共用 30s。
func useTraeHeaderTimeout(src map[string]any, stream bool) bool {
	return stream && strOf(src, "protocol") == "trae"
}

// allowTimeoutFailover 决定无响应超时后是否追加一轮换号。
// 生产按「Trae 流式」判定；测试可临时替换以验证换号行为，
// 因为伪造 trae 源需要真实凭据（Trae 是私有协议），无法在单测里构造。
var allowTimeoutFailover = useTraeHeaderTimeout

var httpClient = &http.Client{
	Timeout: upstreamTotalTimeout,
	Transport: &http.Transport{
		// 2026-12-19 审查修复：拨号时复检目标地址，防 DNS Rebinding 绕过 SSRF 白名单
		DialContext:         guardedDialContext,
		TLSClientConfig:     &tls.Config{MinVersion: tls.VersionTLS12},
		TLSHandshakeTimeout: 10 * time.Second,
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

// streamHTTPClient 只用于流式请求。ResponseHeaderTimeout 仅覆盖响应头到达前；
// 响应头返回后，响应体由 stallReader 的 60s 无新内容检测和 180s 总上限约束。
var streamHTTPClient = func() *http.Client {
	tr := httpClient.Transport.(*http.Transport).Clone()
	tr.ResponseHeaderTimeout = upstreamResponseHeaderTimeout
	return &http.Client{
		Timeout:       upstreamTotalTimeout,
		Transport:     tr,
		CheckRedirect: httpClient.CheckRedirect,
	}
}()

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

// BuildRequest 组装上游请求（仅实现 openai / anthropic 两种标准协议。
// 7 套反代协议各有独立实现，见 upstream_relay.go）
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

	switch protocol {
	case "openai":
		payload := a.UpstreamNormalizeOpenAIBody(body)
		if stream {
			payload["stream"] = true
		}
		// 出口统一剔除顶层 null：见 StripNullFields 说明（AMD 的 Zod 校验
		// 会因 "tools":null 直接 400，而这类空字段分散在各个客户端/SDK）
		payload = StripNullFields(payload)
		raw, err := encodeJSON(payload)
		if err != nil {
			return nil, err
		}
		headers := []HeaderKV{
			{"Content-Type", "application/json"},
			{"Authorization", "Bearer " + upstreamKey},
		}
		headers = mergeExtraHeaders(headers, strOf(src, "extra_headers"))
		return &UpstreamRequest{URL: baseURL, Headers: headers, Payload: raw}, nil

	case "anthropic":
		anth := ChatRequestToAnthropic(body)
		if stream {
			anth["stream"] = true
		}
		anth = StripNullFields(anth)
		raw, err := encodeJSON(anth)
		if err != nil {
			return nil, err
		}
		headers := AnthropicUpstreamHeaders(upstreamKey)
		headers = mergeExtraHeaders(headers, strOf(src, "extra_headers"))
		return &UpstreamRequest{URL: baseURL, Headers: headers, Payload: raw}, nil

	case "workbuddy":
		// WorkBuddy：OpenAI 方言 + 官方客户端身份头 + token 生命周期管理。
		cred := a.WorkBuddyResolveCredential(upstreamKey, intOf(src, "_key_id"))
		if cred == nil {
			// 凭据解析失败时按裸 token 兜底（与 PHP 行为一致）
			cred = &WorkBuddyCred{AccessToken: upstreamKey}
		}
		headers := a.WorkBuddyHeaders(cred, upstreamKey)
		// 传入凭据 domain：国际版网关要求首条消息为 system
		payload := a.WorkBuddyPrepareBody(body, cred.Domain)
		raw, err := encodeJSON(payload)
		if err != nil {
			return nil, err
		}
		headers = mergeExtraHeaders(headers, strOf(src, "extra_headers"))
		return &UpstreamRequest{URL: baseURL, Headers: headers, Payload: raw}, nil

	case "trae":
		// Trae：私有 agent JSON + SSE；凭据为 storage.json 解密后的最小凭据 JSON。
		//
		// 走 Resolve 而不是 Parse：过期凭据先自动续期并回写（2026-12-11）。
		// 直接用 Parse 会让「token 过期」变成永久故障，只能人工重新登录。
		cred := a.TraeResolveCredential(upstreamKey, intOf(src, "_key_id"))
		if cred == nil {
			return nil, fmt.Errorf("Trae 渠道凭据不可用：缺少 token/gateway/appId，请重新上传 storage.json")
		}
		return a.TraeBuildRequest(src, cred, body, stream)

	case "kiro":
		// Kiro：AWS SSO OIDC（Builder ID）+ 私有 JSON + AWS Event Stream 二进制帧。
		cred := KiroParseCredential(upstreamKey)
		if cred == nil {
			return nil, fmt.Errorf("Kiro 渠道凭据不可用：请重新做设备码登录")
		}
		// 凭据过期且有 refreshToken 时先续期（与 PHP kiro_resolve_credential 一致）
		if KiroNeedsRefresh(cred) && cred.RefreshToken != "" {
			if fresh := a.KiroRefreshToken(cred, intOf(src, "_key_id")); fresh != nil {
				cred = fresh
			}
		}
		return a.KiroBuildRequest(src, cred, body, stream)

	case "qoder":
		// Qoder：COSY 签名 + Encode=1 请求体编码（payload 是编码后的裸字节，不能再走 json_encode）。
		cred := a.QoderResolveCredential(upstreamKey, intOf(src, "_key_id"))
		if cred == nil || cred.UID == "" {
			return nil, fmt.Errorf("Qoder 渠道凭据不可用：缺少 token/uid，请重新做 PAT 登录")
		}
		return a.QoderBuildRequest(src, cred, body)

	case "qwen-code":
		// Qwen Code：标准 OpenAI 兼容，请求体原样透传，只补 Bearer 与官方身份头。
		cred := a.QwenResolveCredential(upstreamKey, intOf(src, "_key_id"))
		if cred == nil || cred.AccessToken == "" {
			return nil, fmt.Errorf("Qwen Code 渠道凭据不可用：缺少 accessToken，请重新做设备码登录")
		}
		return QwenBuildRequest(src, cred, body, stream)

	case "iflow":
		// iFlow：标准 OpenAI 兼容，请求体原样透传，只补 Bearer 与 iFlow-Cli 身份头。
		cred := IFlowParseCredential(upstreamKey)
		if cred == nil {
			return nil, fmt.Errorf("iFlow 渠道凭据不可用：请填写有效 API Key")
		}
		return IFlowBuildRequest(src, cred, body, stream)

	case "doubao":
		// 豆包：网页会话 cookie + 私有 JSON + 字节跳动三行帧（非标准 SSE）。
		cred := DoubaoParseCredential(upstreamKey)
		if cred == nil {
			return nil, fmt.Errorf("豆包渠道凭据不可用：缺少必需 cookie（sessionid / sessionid_ss / sid_tt / uid_tt）")
		}
		return DoubaoBuildRequest(src, cred, body, stream)

	case "alipay":
		// 支付宝 MaaS：OpenAI 兼容 + 模型厂商路由字段（provider）校验。
		cred := AlipayParseCredential(upstreamKey)
		if cred == nil {
			return nil, fmt.Errorf("支付宝渠道凭据不可用：请填写有效 API Key")
		}
		return a.AlipayBuildRequest(src, cred, body, stream)

	case "gemini-cli":
		// Gemini CLI：Code Assist 私有 JSON；凭据续期 + 项目号发现在 GeminiPrepareRequest 内。
		return a.GeminiPrepareRequest(src, upstreamKey, body, stream)

	default:
		return nil, fmt.Errorf("upstream: protocol %q 暂未在 Go 侧实现（该渠道仍需使用 PHP 版本）", protocol)
	}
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

// ForwardOnceCtx 带父 context 的单次转发（客户端断开时可及时释放上游连接）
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
	ctx, cancel := context.WithTimeout(parent, upstreamTotalTimeout)
	// 不在这里 cancel：流式响应的 Body 需要活到调用方读完。由调用方或超时自动回收。

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, up.URL, bytes.NewReader(up.Payload))
	if err != nil {
		cancel()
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

	headerTimeout := allowTimeoutFailover(src, stream)
	client := httpClient
	if headerTimeout {
		client = streamHTTPClient
	}
	// 账号级专属出口优先：该账号分配了出口节点且专属端口在监听 → 走它。
	// 这是「一个账号一个出口 IP」的来源；未分配时才退回源级全局代理。
	if c, ok := a.accountProxyClient(src, headerTimeout); ok {
		client = c
	} else if boolOf(src, "use_proxy") {
		if c, ok := a.proxyHTTPClient(headerTimeout); ok {
			client = c
		}
	}

	resp, err := client.Do(req)
	res.Duration = time.Since(start)
	if err != nil {
		cancel()
		// 脱敏：client.Do 失败返回 *url.Error，其文本含完整 URL 与 query。
		// 上游若把凭据（豆包 msToken 等）拼进 query，这里不清掉就会随
		// res.Err.Error() → request_logs.error_message → 用户日志页外泄。
		res.Err = redactURLError(err)
		return res
	}
	res.HTTP = resp.StatusCode
	res.Header = resp.Header
	res.RetryAfter = parseRetryAfter(resp.Header.Get("Retry-After"))
	res.Location = resp.Header.Get("Location")

	if stream && resp.StatusCode >= 200 && resp.StatusCode < 300 {
		// 流式：把 Body 交给调用方（外层包一层停滞检测）。
		//
		// 关键：必须把 cancel 挂到 StreamBody 的 Close 上。
		// 只关 Body 不取消 context，http.Transport 不会回收这条到上游的连接
		// （实测：10 次流式后 10 个 :443 连接常驻，fd 从 42 涨到 52 且不回落）。
		res.StreamBody = &cancelOnClose{ReadCloser: newStallReader(resp.Body, 60*time.Second), cancel: cancel}
		res.cancel = cancel
		return res
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 32<<20))
	resp.Body.Close()
	cancel()
	if err != nil {
		res.Err = err
		return res
	}
	res.Body = body
	return res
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

// stallReader 停滞检测：连续 timeout 内没有读到任何字节则判定停滞。
// 详细决策记录已移入知识库与提交说明。
type stallReader struct {
	rc      io.ReadCloser
	timeout time.Duration

	mu    sync.Mutex
	rd    *time.Timer
	fired bool // 定时器已触发：判定停滞，底层 Body 已被关闭
}

func newStallReader(rc io.ReadCloser, timeout time.Duration) *stallReader {
	return &stallReader{rc: rc, timeout: timeout}
}

// ---- 合并自 upstream_part4.go ----

// 本文件由 upstream.go 按职责拆分而来（原文件超 200 行硬上限）。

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
func (a *App) proxyClientForURL(proxyURL string, headerTimeout bool) (*http.Client, bool) {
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
