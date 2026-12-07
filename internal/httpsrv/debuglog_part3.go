// 本文件由 debuglog.go 按职责拆分而来（原文件超 200 行硬上限）。
package httpsrv

import (
	"aiapigo/internal/app"
	"bufio"
	"encoding/json"
	"net"
	"net/http"
	"strings"
)

// Flush 把 Flush 透传给底层 ResponseWriter。
//
// 为什么必须显式实现：statusRecorder 内嵌的是 http.ResponseWriter **接口**，
// 内嵌接口只提升接口上声明的方法，Flush/Hijack 这类可选能力不会自动继承。
// 于是包装之后，chat.go 里的 w.(http.Flusher) 断言必然失败，所有流式请求
// （stream:true）都会返回 500「服务器不支持流式响应」——即使底层连接完全
// 支持流式。这是包装 ResponseWriter 最经典的坑，非流式请求不受影响，所以
// 只测非流式根本发现不了。
func (s *statusRecorder) Flush() {
	if f, ok := s.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

// Hijack 透传连接劫持能力（WebSocket/协议升级场景需要）。
// 与 Flush 同理：内嵌接口不会自动继承它。
func (s *statusRecorder) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	h, ok := s.ResponseWriter.(http.Hijacker)
	if !ok {
		return nil, nil, http.ErrNotSupported
	}
	return h.Hijack()
}

// debugCapture 中间件：把 4xx/5xx 响应记进 debug.log
//
// 放在 recoverPanic 内层、业务 handler 外层，能同时覆盖
// 「业务主动 apiErr」与「panic 兜底」两条错误路径。
// 只记错误，正常请求零开销（仅一层 Write 包装）。
func debugCapture(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rec := &statusRecorder{ResponseWriter: w}
		next.ServeHTTP(rec, r)

		if rec.status < 400 {
			return
		}
		// 从 JSON 响应体里抽 error 文案，作为人可读原因。
		//
		// rec.body.Bytes() 只取底层切片（零拷贝），随后**只做一次**
		// string() 转换，msg 与 raw 共用这一份；旧实现 msg 与 raw 各
		// String() 一次（响应体被复制两遍）。
		body := rec.body.Bytes()
		rb := string(body)
		msg := strings.TrimSpace(rb)
		var doc struct {
			Error any `json:"error"`
		}
		if json.Unmarshal(body, &doc) == nil {
			switch v := doc.Error.(type) {
			case string:
				msg = v
			case map[string]any:
				if s, ok := v["message"].(string); ok {
					msg = s
				}
			}
		}
		// 静态资源的 404 噪音很大（favicon 等），不记
		if rec.status == 404 && strings.Contains(r.URL.Path, ".") &&
			!strings.HasSuffix(r.URL.Path, ".php") {
			return
		}
		// 登录态探测不算错误。
		//
		// route=me / csrf 是前端在**每个页面加载时**主动调用的探针：
		// 未登录时它们本来就该返回 401，前端据此跳登录页。
		// 把它记成错误会让调试浮层长期挂着一条红色的「401 未登录」，
		// 管理员会误以为系统坏了——实测就产生了这种误报。
		route := r.URL.Query().Get("route")
		// 只跳过「页面加载时的登录态探针」，其余 401 一律记录。
		//
		// 早期这里写的是 `route == "me" || route == "csrf" || route == ""`，
		// 而管理端所有接口在未登录时都回 401——排查时开调试却发现日志全空，
		// 正是因为「登录失效」这类最需要看到的故障被这条规则一起吞掉了。
		// 现在只排除前端每次加载必调的 me/csrf 两个探针。
		if rec.status == 401 && (route == "me" || route == "csrf") {
			return
		}

		// raw 必须是**响应原文**，不是再解析一遍的 msg。
		//
		// 缺陷（2026-11-25 修复）：这里原先传的是 `""`，于是调试浮层的
		// 「原始：」一行永远不出现——前端 debug-overlay-render.js 明明
		// 有 `e.raw` 分支，但后端从来没填过。用户反馈「调试列表看不到
		// 原始错误」的根因就在这里：不是前端不显示，是后端压根没采集。
		//
		// 取响应体的意义：msg 只保留了 error 字段的文案，而真实排查需要
		// 看到完整 JSON（是否带 code/type/字段名、上游原文是否被包了一层）。
		// 截断到 4KB：调试日志是给人看的，超长响应体对定位没有额外价值，
		// 反而会让浮层一次渲染几 MB 文本卡死。
		raw := app.TruncRunesEllipsis(rb, 4096)
		logRequestError(r, rec.status, msg, raw, "")
	})
}
