// 本文件由 upstream.go 按职责拆分而来（原文件超 200 行硬上限）。
package app

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
)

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
	if boolOf(src, "use_proxy") {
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
// 正常长回答是持续有字节的，只有「上游接了连接却不回数据」才会命中。
//
// 2026-12-07 整改（审查 06 🟡7）：
//   - rd 原先在 Read / Close 之间无同步访问（cancelOnClose.Close 会从超时与
//     上层两条路径并发进来），现在统一由 mu 保护；
//   - 停滞判定原先靠 err.Error() 含 "use of closed" 猜。Go 对已关闭的
//     http body 报的是 "http: read on closed response body"，不含该子串，
//     于是停滞被当成普通读错，streamFailReason 里给用户的文案丢了「停滞」
//     语义。现在改成显式状态位 fired（定时器真正触发才置位），不再匹配
//     任何错误文本。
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
