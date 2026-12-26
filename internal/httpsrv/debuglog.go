// 调试浮层的后端支撑：错误收集、分页查询、清空。
// 详细决策记录已移入知识库与提交说明。
package httpsrv

import (
	"aiapigo/internal/app"
	"aiapigo/internal/observability"
	"bufio"
	"bytes"
	"encoding/json"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

// DebugLogEntry 一条调试日志
type DebugLogEntry struct {
	Time   string `json:"time"`
	Level  string `json:"level"`  // ERROR / WARN / PANIC
	Screen string `json:"screen"` // 界面标识：api_sources / models / relay / login ...
	Action string `json:"action"` // 操作：route 名或动作描述
	Method string `json:"method"` // HTTP 方法
	Path   string `json:"path"`   // 请求 URI
	Status int    `json:"status"` // HTTP 状态码
	Msg    string `json:"msg"`    // 面向人的原因
	Raw    string `json:"raw"`    // 原始错误（数据库报错等）
	Stack  string `json:"stack"`  // 堆栈（仅 panic / 调试开启时）
	// RequestID 阶段 8 T8.1：统一请求 ID，与 request_logs / 审计 / 告警串联
	RequestID string `json:"request_id,omitempty"`
}

// debugLogPath 日志文件路径
func (s *Server) debugLogPath() string {
	return filepath.Join(s.App.Cfg.RuntimeDir, "debug.log")
}

// AppendDebugLog 追加一条调试日志
//
// 无论调试开关是否开启都会写：生产环境排查故障时，日志是唯一线索
// （PHP 侧 debug_emit 同样「始终进 error_log，DEBUG 时额外落文件」）。
// 体积风险由「只记 4xx/5xx 与 panic」控制——正常请求不落盘。
func (s *Server) AppendDebugLog(e DebugLogEntry) {
	// 写入层统一清洗（阶段 7 T7.15）：任何入口传进来的文本都在这里过一遍
	// 脱敏 + 控制字符转义 + 长度截断——不能只依赖调用方各自做一次。
	// 这一步必须放在 json.Marshal 之前：先清洗再序列化，控制字符已被转成
	// 可见的 \uXXXX 文本，序列化只会再转义一次反斜杠，绝不会产生裸换行。
	e = sanitizeDebugLogEntry(e)
	b, err := json.Marshal(e)
	if err != nil {
		return
	}
	line := append(b, '\n')
	s.debugMu.Lock()
	defer s.debugMu.Unlock()
	f, err := s.debugFileHandle()
	if err != nil {
		return
	}
	if _, err := f.Write(line); err != nil {
		// 句柄失效（磁盘满 / 文件被外部删除）：关闭，下次写入时重开
		s.closeDebugFileLocked()
		return
	}
	s.debugSize += int64(len(line))
}

// sanitizeDebugLogEntry 对一条调试日志的每个文本字段统一清洗：
// 脱敏（Key/Authorization/查询串/密码）+ 控制字符转义 + 按字段长度截断。
// Time 是服务端生成的，不经过用户输入；Level/Method 也做一次轻量清洗。
func sanitizeDebugLogEntry(e DebugLogEntry) DebugLogEntry {
	if e.Time != "" {
		e.Time = app.SanitizeLogText(e.Time, 32)
	}
	e.Level = app.SanitizeLogText(e.Level, 16)
	e.Screen = app.SanitizeLogText(e.Screen, 40)
	e.Action = app.SanitizeLogText(e.Action, 120)
	e.Method = app.SanitizeLogText(e.Method, 16)
	e.Path = app.SanitizeLogText(e.Path, 200)
	e.Msg = app.SanitizeLogText(e.Msg, 500)
	e.Raw = app.SanitizeLogText(e.Raw, 4096)
	e.Stack = app.SanitizeLogText(e.Stack, 4000)
	e.RequestID = app.SanitizeLogText(e.RequestID, 64)
	return e
}

// screenFromPath 从请求路径推断「哪个界面」
//
// 前端页面与 API 是分开的，光有 /api/admin 看不出是哪个页面的错，
// 因此取值优先级：显式 X-Debug-Screen 头（前端可带）> Referer 里的目录 > 路径推断。
func screenFromPath(r *http.Request) string {
	if r == nil {
		return "unknown"
	}
	if v := strings.TrimSpace(r.Header.Get("X-Debug-Screen")); v != "" {
		return v
	}
	ref := r.Header.Get("Referer")
	if ref != "" {
		if i := strings.Index(ref, "/"); i >= 0 {
			// 取 /yqapi/models.html → models
			seg := ref
			if j := strings.Index(seg, "?"); j >= 0 {
				seg = seg[:j]
			}
			parts := strings.Split(seg, "/")
			if len(parts) > 0 {
				last := parts[len(parts)-1]
				if base := strings.TrimSuffix(last, ".html"); base != "" && base != last {
					return base
				}
				if len(parts) >= 2 {
					prev := parts[len(parts)-2]
					if prev != "" && !strings.Contains(prev, ":") {
						return prev
					}
				}
			}
		}
	}
	p := r.URL.Path
	switch {
	case strings.HasPrefix(p, "/v1"):
		return "gateway"
	case strings.Contains(p, "/api/user"):
		return "user_api"
	case strings.Contains(p, "/api/admin"):
		return "admin_api"
	}
	return "static"
}

// ReadDebugLog 读取最近 limit 条日志（新的在前）
//
// reverse=true 时按时间倒序（后台默认看最新的错）。
// 只读文件尾部 maxBytes，避免大文件全量载入。
func (s *Server) ReadDebugLog(limit int, screen string) []DebugLogEntry {
	if limit <= 0 || limit > 5000 {
		limit = 500
	}
	path := s.debugLogPath()
	f, err := os.Open(path)
	if err != nil {
		return []DebugLogEntry{}
	}
	defer f.Close()

	fi, err := f.Stat()
	if err != nil {
		return []DebugLogEntry{}
	}
	const maxBytes = 8 << 20 // 尾部 8MB
	start := int64(0)
	if fi.Size() > maxBytes {
		start = fi.Size() - maxBytes
	}
	if _, err := f.Seek(start, 0); err != nil {
		return []DebugLogEntry{}
	}

	out := []DebugLogEntry{}
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 64*1024), 1<<20)
	for sc.Scan() {
		line := bytes.TrimSpace(sc.Bytes())
		if len(line) == 0 {
			continue
		}
		var e DebugLogEntry
		if json.Unmarshal(line, &e) != nil {
			// 兼容历史纯文本行：整行塞进 Msg
			out = append(out, DebugLogEntry{Level: "INFO", Msg: string(line)})
			continue
		}
		if screen != "" && screen != "all" && !strings.EqualFold(e.Screen, screen) {
			continue
		}
		out = append(out, e)
	}
	// 取最后 limit 条，并反转成「新的在前」
	if len(out) > limit {
		out = out[len(out)-limit:]
	}
	for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
		out[i], out[j] = out[j], out[i]
	}
	return out
}

// ---- 合并自 debuglog_part2.go ----

// 本文件由 debuglog.go 按职责拆分而来（原文件超 200 行硬上限）。

// DebugLogScreens 日志里出现过的界面清单（供前端下拉筛选）
func (s *Server) DebugLogScreens() []string {
	entries := s.ReadDebugLog(5000, "")
	set := map[string]bool{}
	for _, e := range entries {
		if e.Screen != "" {
			set[e.Screen] = true
		}
	}
	out := make([]string, 0, len(set))
	for k := range set {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// DebugLogStats 日志概览：条数、大小、各界面错误数
func (s *Server) DebugLogStats() map[string]any {
	path := s.debugLogPath()
	size := int64(0)
	if fi, err := os.Stat(path); err == nil {
		size = fi.Size()
	}
	entries := s.ReadDebugLog(5000, "")
	byScreen := map[string]int{}
	for _, e := range entries {
		key := e.Screen
		if key == "" {
			key = "unknown"
		}
		byScreen[key]++
	}
	return map[string]any{
		"size":      size,
		"count":     len(entries),
		"by_screen": byScreen,
		"file":      path,
		"truncated": size > 8<<20,
	}
}

// errLoggerInstance 便于在包级函数里写日志（apiErr 拿不到 *Server）
//
// 用原子变量挂一个「当前 Server」，启动时注册。多实例部署时最后注册者生效，
// 但本项目是单实例（与 PHP 的 FPM 单机一致），够用。
var errLoggerInstance atomicServerPtr

type atomicServerPtr struct {
	mu sync.RWMutex
	v  *Server
}

func (a *atomicServerPtr) set(s *Server) {
	a.mu.Lock()
	a.v = s
	a.mu.Unlock()
}

func (a *atomicServerPtr) get() *Server {
	a.mu.RLock()
	defer a.mu.RUnlock()
	return a.v
}

// RegisterErrLogger 启动时调用，让包级 apiErr 能把错误落到 debug.log
func RegisterErrLogger(s *Server) { errLoggerInstance.set(s) }

// logRequestError 包级函数可调用的错误落盘入口
func logRequestError(r *http.Request, status int, msg, raw string, stack string) {
	s := errLoggerInstance.get()
	if s == nil {
		return
	}
	// 只记 4xx/5xx：正常请求不落盘，避免日志被日常流量撑爆
	if status < 400 {
		return
	}
	level := "ERROR"
	if status < 500 {
		level = "WARN"
	}
	if stack != "" {
		level = "PANIC"
	}
	action := ""
	rid := ""
	if r != nil {
		rid = observability.RequestIDFrom(r.Context())
		action = r.URL.Query().Get("route")
		if action == "" {
			action = r.URL.Path
		}
	}
	s.AppendDebugLog(DebugLogEntry{
		RequestID: rid,
		Level:     level,
		Screen:    screenFromPath(r),
		Action:    action,
		Method:    reqMethod(r),
		Path:      reqURI(r),
		Status:    status,
		Msg:       msg,
		Raw:       raw,
		Stack:     stack,
	})
}

func reqMethod(r *http.Request) string {
	if r == nil {
		return ""
	}
	return r.Method
}

func reqURI(r *http.Request) string {
	if r == nil {
		return ""
	}
	return r.URL.RequestURI()
}

var _ = time.Now

// statusRecorder 包一层 ResponseWriter，记录最终状态码与响应体前若干字节
//
// 为什么记响应体：错误原因（如「用户名或密码错误」「查询失败」）就在 body 里，
// 只在中间件层拿状态码是拿不到人可读原因的。截断到 2KB 足够放下 JSON 错误体。
type statusRecorder struct {
	http.ResponseWriter
	status int
	body   bytes.Buffer
}

func (s *statusRecorder) WriteHeader(code int) {
	if s.status == 0 {
		s.status = code
	}
	s.ResponseWriter.WriteHeader(code)
}

func (s *statusRecorder) Write(b []byte) (int, error) {
	if s.status == 0 {
		s.status = http.StatusOK
	}
	if s.body.Len() < 2048 {
		remain := 2048 - s.body.Len()
		if len(b) <= remain {
			s.body.Write(b)
		} else {
			s.body.Write(b[:remain])
		}
	}
	return s.ResponseWriter.Write(b)
}

// ---- 合并自 debuglog_part3.go ----

// 本文件由 debuglog.go 按职责拆分而来（原文件超 200 行硬上限）。

// Flush 把 Flush 透传给底层 ResponseWriter。
// 详细决策记录已移入知识库与提交说明。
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
		// 详细决策记录已移入知识库与提交说明。
		route := r.URL.Query().Get("route")
		// 只跳过「页面加载时的登录态探针」，其余 401 一律记录。
		// 详细决策记录已移入知识库与提交说明。
		if rec.status == 401 && (route == "me" || route == "csrf" ||
			route == "debug_log" || route == "debug_clear_log" || route == "debug_status") {
			return
		}

		// raw 必须是**响应原文**，不是再解析一遍的 msg。
		// 详细决策记录已移入知识库与提交说明。
		raw := app.TruncRunesEllipsis(rb, 4096)
		logRequestError(r, rec.status, msg, raw, "")
	})
}
