// 上游转发：请求组装、单次转发、流式接管、失败换源。
//
// 与 PHP common/proxy-*.php 对齐的关键约束（每一条都是线上事故换来的）：
//   - 总超时 180s（原 300s 太长，上游挂起会白占连接很久）
//   - 停滞检测：连续 60s 零字节即断开（正常长回答是持续有字节的）
//   - 不跟随上游 3xx（缩小 SSRF 面）
//   - 捕获 Retry-After 用于 429 挂起重试
//   - 流式模式错误 body 不吐给客户端（否则客户端把 JSON 错误当 SSE 解析）
package app

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// UpstreamRequest 组装好的上游请求
type UpstreamRequest struct {
	URL     string
	Headers []HeaderKV
	Payload []byte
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
// 超时策略对齐 PHP cURL：
//   - 总超时 180s
//   - 连接超时 10s
//   - 停滞检测用 ResponseHeaderTimeout + 自定义读超时：连续 60s 无数据即断开
var httpClient = &http.Client{
	Timeout: 180 * time.Second,
	Transport: &http.Transport{
		DialContext: (&net.Dialer{
			Timeout:   10 * time.Second,
			KeepAlive: 30 * time.Second,
		}).DialContext,
		TLSClientConfig:       &tls.Config{MinVersion: tls.VersionTLS12},
		TLSHandshakeTimeout:   10 * time.Second,
		MaxIdleConns:          100,
		MaxIdleConnsPerHost:   10,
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

// BuildRequest 组装上游请求（仅实现 openai / anthropic 两种标准协议。
// 7 套反代协议各有独立实现，见 upstream_relay.go）
func (a *App) BuildRequest(src map[string]any, upstreamKey string, body map[string]any, stream bool) (*UpstreamRequest, error) {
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
		cred := TraeParseCredential(upstreamKey)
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
		return QoderBuildRequest(src, cred, body)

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

// mergeExtraHeaders 合并源自定义请求头；过滤含 CR/LF 的键值，防请求头注入
func mergeExtraHeaders(headers []HeaderKV, extraJSON string) []HeaderKV {
	extra := jsonMap(extraJSON)
	for k, v := range extra {
		if k == "" || strings.ContainsAny(k, "\r\n") || strings.ContainsAny(v, "\r\n") {
			continue
		}
		headers = append(headers, HeaderKV{k, v})
	}
	return headers
}

// StripNullFields 剔除请求体里值为 null 的顶层字段（发上游前的最后一道兜底）
//
// 为什么必须有：OpenAI 兼容网关普遍用 Zod/JSON-Schema 校验，且很多字段
// 声明为「可选但必须是某种类型」。客户端（尤其是各家 SDK）在「没有该参数」
// 时常见两种写法——省略字段，或显式写 null。前者无害，后者会被严格校验的
// 上游直接拒掉。线上实测（AMD 源 DeepSeek-V4.1-Flash）：
//
//	400 {"success":false,"error":{"issues":[{"code":"invalid_type",
//	     "expected":"array","received":"null","path":["tools"],
//	     "message":"Expected array, received null"}],"name":"ZodError"}}
//
// 这类请求本该由各字段的归一逻辑处理，但那种「逐个字段打补丁」的做法必然
// 遗漏（本项目里 prepare.go 修 tools 后，同样的坑还会出现在 tool_choice /
// stop / stream_options 等任意字段上）。因此在**序列化前的唯一出口**统一清理：
// 「没有这个参数」的规范表达是字段缺失，不是 null。
//
// 只处理顶层字段：嵌套结构里的 null 往往有语义（如 message.content=null
// 表示纯 tool_calls），动它会改变语义。顶层 null 一律等价于「没传」。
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

	ctx, cancel := context.WithTimeout(parent, 180*time.Second)
	// 不在这里 cancel：流式响应的 Body 需要活到调用方读完。由调用方或超时自动回收。

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, up.URL, bytes.NewReader(up.Payload))
	if err != nil {
		cancel()
		res.Err = err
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

	client := httpClient
	if boolOf(src, "use_proxy") {
		if c, ok := a.proxyHTTPClient(); ok {
			client = c
		}
	}

	resp, err := client.Do(req)
	res.Duration = time.Since(start)
	if err != nil {
		cancel()
		res.Err = err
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

// cancelFn 记录取消函数，流式结束后必须调用以释放连接
type cancelHolder struct{ cancelFn context.CancelFunc }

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

// stallReader 停滞检测：连续 timeout 内没有读到任何字节则返回错误。
// 正常长回答是持续有字节的，只有「上游接了连接却不回数据」才会命中。
type stallReader struct {
	rc      io.ReadCloser
	timeout time.Duration
	rd      *time.Timer
}

func newStallReader(rc io.ReadCloser, timeout time.Duration) *stallReader {
	return &stallReader{rc: rc, timeout: timeout}
}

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
