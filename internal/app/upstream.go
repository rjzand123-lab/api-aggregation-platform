// 上游转发：请求组装、单次转发、流式接管、失败换源。
//
// 与 PHP common/proxy-*.php 对齐的关键约束（每一条都是线上事故换来的）：
//   - 总超时 180s（原 300s 太长，上游挂起会白占连接很久）
//   - Trae 流式响应头等待 30s：上游不开门就尽快失败换号，不等满总超时
//   - 响应体停滞检测：连续 60s 零字节即断开（正常长回答是持续有字节的）
//   - 不跟随上游 3xx（缩小 SSRF 面）
//   - 捕获 Retry-After 用于 429 挂起重试
//   - 流式模式错误 body 不吐给客户端（否则客户端把 JSON 错误当 SSE 解析）
package app

import (
	"context"
	"crypto/tls"
	"errors"
	"io"
	"net"
	"net/http"
	"strings"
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
// 超时策略：
//   - 总超时 180s；连接超时 10s
//   - 只有流式客户端启用 30s 响应头超时；非流式可能等完整回答后才返回响应头
//   - 响应体另用自定义读超时：连续 60s 无数据即断开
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
		DialContext: (&net.Dialer{
			Timeout:   10 * time.Second,
			KeepAlive: 30 * time.Second,
		}).DialContext,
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
