// 逻辑错误探针：捕获「HTTP 200 但功能实际没生效」的静默失败。
//
// 为什么需要这个文件：
//
//	原调试体系只在 status >= 400 时落 debug.log（见 debuglog_part2.go 的
//	captureDebugLog）。但实测中「某个 bug 导致功能无法使用」的典型表现
//	恰恰是 **HTTP 200 + {ok:false}** 或 **HTTP 200 + 空数据**：
//	  - 查询语句写错 → err != nil 被 `if err == nil` 吞掉 → 返回 items:[]
//	  - 字段名前后端不一致 → 前端读到 undefined → 界面空白，接口 200
//	  - 参数没传对 → 后端走默认分支 → 返回空列表，接口 200
//	这些情况下状态码完全正常，调试面板一条记录都没有，排查时无从下手。
//
// 判定思路（保守，只在调试开启时生效，且只对管理端请求生效）：
//
//	在响应体写入前嗅探 JSON，出现以下任一「可疑信号」就记一条 LOGIC 级日志：
//	  1. ok=false 但状态码 < 400          → 业务失败伪装成成功
//	  2. error / err 字段非空但状态码 < 400 → 同上（不同接口字段名不同）
//	  3. 主数据字段是空数组/空对象/nil，且该路由预期有数据 → 「空结果」
//
// 第 3 条靠「路由 → 预期字段」白名单，避免把「本来就可以为空」的接口刷屏。
//
// 关联：debuglog.go（存储与查询）、debuglog_part2.go（4xx/5xx 采集）、
// static/js/debug-overlay.js（前端展示，LOGIC 级别单独分组）。
package httpsrv

import (
	"bufio"
	"bytes"
	"encoding/json"
	"net"
	"net/http"
	"sync"
)

// logicProbeMu 串行化「可疑响应」的判定与写入
var logicProbeMu sync.Mutex

// logicProbeSeen 同一「界面+操作+原因」在本次进程内只记一次
//
// 为什么要去重：一个坏掉的接口会被前端轮询反复调用（如反代积分刷新、
// 看板自动刷新），不去重的话 debug.log 一分钟就被同一条错误刷满，
// 反而把真正不同的错误挤掉。去重后「有哪些不同的逻辑故障」一目了然。
var logicProbeSeen = map[string]bool{}

// emptyDataFields 各路由的「主数据字段」：这些字段为空即视为「空结果」
//
// 只列「有数据时必然非空」的列表型字段。像 dashboard 的汇总数字、
// settings 的单值配置不在此列（它们为空是合法的）。
//
// key 是 route 名（admin/user 通用），value 是响应 data 里必须非空的字段。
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
//
// **缺这个方法时调试模式反而是「残缺」的**（2026-12-08 修）：debugProbeWrap
// 只在调试开启时把 w 包成 logicProbeBody，而 apiErr 靠类型断言
// adminMarker 判断「要不要附 debug:{at,stack}」。内嵌的 http.ResponseWriter
// 是接口，只提升接口上声明的方法，IsAdminResponse 不会自动继承 ——
// 于是恰好「调试开着」的时候断言失败，管理员触发的 5xx 反而拿不到
// 文件:行号与堆栈。用户看到的就是「开了调试但内容不全」。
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
		Level:  "LOGIC",
		Screen: l.screen,
		Action: l.route,
		Method: reqMethod(r),
		Path:   reqURI(r),
		Status: l.status,
		Msg:    msg,
		Raw:    detail,
	})
}
