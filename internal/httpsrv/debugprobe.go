// 逻辑错误探针：捕获「HTTP 200 但功能实际没生效」的静默失败（如 ok=false、空数据）。
// 仅在调试开启且管理端请求时，响应写入前嗅探 JSON 的可疑信号并记 LOGIC 日志；
// 空结果靠「路由 → 预期字段」白名单，避免误刷屏。
// 关联：debuglog.go、debuglog_part2.go、static/js/debug-overlay.js。
package httpsrv

import (
	"bufio"
	"bytes"
	"encoding/json"
	"net"
	"net/http"
	"sync"

	"aiapigo/internal/observability"
)

// logicProbeMu 串行化「可疑响应」的判定与写入
var logicProbeMu sync.Mutex

// logicProbeSeen 同一「界面+操作+原因」在本次进程内只记一次
//
// 为什么要去重：一个坏掉的接口会被前端轮询反复调用（如反代积分刷新、
// 看板自动刷新），不去重的话 debug.log 一分钟就被同一条错误刷满，
// 反而把真正不同的错误挤掉。去重后「有哪些不同的逻辑故障」一目了然。
var logicProbeSeen = map[string]bool{}

// emptyDataFields 各路由的「主数据字段」：为空即视为空结果。
// 只列有数据时必然非空的列表型字段（dashboard 汇总、settings 单值不列）。
var emptyDataFields = map[string][]string{
	// 管理端列表类
	"users":         {"users"},
	"keys":          {"keys"},
	"logs":          {"groups"},
	"sources":       {"sources"},
	"models":        {"items"},
	"price_list":    {"prices"},
	"redeem_list":   {"items"},
	"balance_logs":  {"logs"},
	"key_quotas":    {"quotas"},
	"relay_sources": {"sources"},
	// 用户端列表类
	"me":        nil, // 单对象接口，不做空判定
	"overview":  nil,
	"user_keys": nil,
	// 公开接口
	"public_prices":  {"models"},
	"public_sources": {"sources"},
	"public_models":  {"models"},
}

// logicProbeBody 包装 ResponseWriter，嗅探 JSON 响应体里的可疑信号
//
// 只在调试开启 + 管理端请求时启用（见 debugProbeWrap）。
type logicProbeBody struct {
	http.ResponseWriter
	buf        bytes.Buffer
	route      string
	screen     string
	status     int
	wroteHead  bool
	probeOn    bool
	captureMax int
}

// WriteHeader 记录状态码
func (l *logicProbeBody) WriteHeader(code int) {
	l.status = code
	l.wroteHead = true
	l.ResponseWriter.WriteHeader(code)
}

// Write 暂存响应体（调试开启时才缓冲）
func (l *logicProbeBody) Write(b []byte) (int, error) {
	if !l.wroteHead {
		l.status = http.StatusOK
		l.wroteHead = true
	}
	// 只缓冲前 256KB：够判断结构，又不至于把大响应全留内存
	if l.probeOn && l.buf.Len() < l.captureMax {
		room := l.captureMax - l.buf.Len()
		if len(b) <= room {
			l.buf.Write(b)
		} else {
			l.buf.Write(b[:room])
		}
	}
	return l.ResponseWriter.Write(b)
}

// IsAdminResponse 透传「本次响应来自管理端」标记。
// 必须显式转发：内嵌 http.ResponseWriter 是接口，方法不会自动继承，
// 否则调试开启时 adminMarker 断言失败，管理员 5xx 拿不到堆栈。
func (l *logicProbeBody) IsAdminResponse() bool {
	type adminMarker interface{ IsAdminResponse() bool }
	if m, ok := l.ResponseWriter.(adminMarker); ok {
		return m.IsAdminResponse()
	}
	return false
}

// Flush 实现 http.Flusher（流式响应必须，否则 SSE 会挂）
func (l *logicProbeBody) Flush() {
	if f, ok := l.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

// Hijack 实现 http.Hijacker（WebSocket/连接劫持必须）
func (l *logicProbeBody) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	h, ok := l.ResponseWriter.(http.Hijacker)
	if !ok {
		return nil, nil, http.ErrNotSupported
	}
	return h.Hijack()
}

// finish 响应结束后判定并记录可疑信号
func (l *logicProbeBody) finish(s *Server, r *http.Request) {
	if !l.probeOn || l.buf.Len() == 0 {
		return
	}
	// 4xx/5xx 已由 captureDebugLog 记录，这里只管「成功但有嫌疑」
	if l.status >= 400 {
		return
	}
	// 只解析 JSON 对象（接口响应）；HTML/静态资源不碰
	raw := l.buf.Bytes()
	trimmed := bytes.TrimLeft(raw, " \t\r\n")
	if len(trimmed) == 0 || trimmed[0] != '{' {
		return
	}
	var doc map[string]any
	if json.Unmarshal(raw, &doc) != nil {
		return
	}

	msg, detail := logicSuspicion(l.route, doc)
	if msg == "" {
		return
	}

	logicProbeMu.Lock()
	key := l.screen + "|" + l.route + "|" + msg
	if logicProbeSeen[key] {
		logicProbeMu.Unlock()
		return
	}
	logicProbeSeen[key] = true
	logicProbeMu.Unlock()

	s.AppendDebugLog(DebugLogEntry{
		RequestID: requestIDOf(r),
		Level:     "LOGIC",
		Screen:    l.screen,
		Action:    l.route,
		Method:    reqMethod(r),
		Path:      reqURI(r),
		Status:    l.status,
		Msg:       msg,
		Raw:       detail,
	})
}

// requestIDOf 从请求 ctx 取统一请求 ID；nil 请求返回空串
func requestIDOf(r *http.Request) string {
	if r == nil {
		return ""
	}
	return observability.RequestIDFrom(r.Context())
}
