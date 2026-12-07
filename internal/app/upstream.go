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
	"context"
	"crypto/tls"
	"io"
	"net"
	"net/http"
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
