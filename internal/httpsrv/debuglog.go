// 调试浮层的后端支撑：错误收集、分页查询、清空。
//
// 为什么需要这一层：Go 侧原本只把调试信息塞进 JSON 的 debug 字段，
// 管理员必须在 F12 里翻响应体才能看到——而 PHP 侧一直有 HTML 浮层。
// 这里补上「页面自己能看见」的能力，同时把错误按**界面/操作**归类落盘，
// 这样「API源有哪些报错」可以直接在后台按钮里读，不用连服务器。
//
// 存储：runtime/debug.log，一行一条 JSON（JSONL）。
// 选 JSONL 而不是纯文本：字段可检索、可结构化展示（时间/界面/操作/状态码/原因）。
// 读取时只读文件尾部 N KB，日志涨到几百 MB 也不会把内存吃爆。
package httpsrv

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

// debugLogMu 串行化日志写入（多请求并发时避免行间穿插）
var debugLogMu sync.Mutex

// DebugLogEntry 一条调试日志
type DebugLogEntry struct {
	Time   string `json:"time"`
	Level  string `json:"level"`   // ERROR / WARN / PANIC
	Screen string `json:"screen"`  // 界面标识：api_sources / models / relay / login ...
	Action string `json:"action"`  // 操作：route 名或动作描述
	Method string `json:"method"`  // HTTP 方法
	Path   string `json:"path"`    // 请求 URI
	Status int    `json:"status"`  // HTTP 状态码
	Msg    string `json:"msg"`     // 面向人的原因
	Raw    string `json:"raw"`     // 原始错误（数据库报错等）
	Stack  string `json:"stack"`   // 堆栈（仅 panic / 调试开启时）
}

// DebugLogPath 日志文件路径
func (s *Server) debugLogPath() string {
	return filepath.Join(s.App.Cfg.RuntimeDir, "debug.log")
}

// AppendDebugLog 追加一条调试日志
//
// 无论调试开关是否开启都会写：生产环境排查故障时，日志是唯一线索
// （PHP 侧 debug_emit 同样「始终进 error_log，DEBUG 时额外落文件」）。
// 体积风险由「只记 4xx/5xx 与 panic」控制——正常请求不落盘。
func (s *Server) AppendDebugLog(e DebugLogEntry) {
	if e.Time == "" {
		e.Time = s.App.Now().Format("2006-01-02 15:04:05")
	}
	// 单条错误最多 64KB：堆栈可能很长，但日志文件不该被一条错误撑爆
	if len(e.Stack) > 64*1024 {
		e.Stack = e.Stack[:64*1024] + "\n…（截断）"
	}
	if len(e.Raw) > 4096 {
		e.Raw = e.Raw[:4096] + "…（截断）"
	}
	b, err := json.Marshal(e)
	if err != nil {
		return
	}
	path := s.debugLogPath()
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		return
	}
	debugLogMu.Lock()
	defer debugLogMu.Unlock()
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0644)
	if err != nil {
		return
	}
	defer f.Close()
	_, _ = f.Write(append(b, '\n'))
}

// screenFromPath 从请求路径推断「哪个界面」
//
// 前端页面与 API 是分开的，光有 /api/admin.php 看不出是哪个页面的错，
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
	case strings.Contains(p, "user.php"):
		return "user_api"
	case strings.Contains(p, "admin.php"):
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
	if r != nil {
		action = r.URL.Query().Get("route")
		if action == "" {
			action = r.URL.Path
		}
	}
	s.AppendDebugLog(DebugLogEntry{
		Level:  level,
		Screen: screenFromPath(r),
		Action: action,
		Method: reqMethod(r),
		Path:   reqURI(r),
		Status: status,
		Msg:    msg,
		Raw:    raw,
		Stack:  stack,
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

// FormatDebugLogSize 人读的体积文案
func FormatDebugLogSize(n int64) string {
	if n < 1024 {
		return fmt.Sprintf("%d B", n)
	}
	if n < 1024*1024 {
		return fmt.Sprintf("%.1f KB", float64(n)/1024)
	}
	return fmt.Sprintf("%.1f MB", float64(n)/(1024*1024))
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
		// 从 JSON 响应体里抽 error 文案，作为人可读原因
		msg := strings.TrimSpace(rec.body.String())
		var doc struct {
			Error any `json:"error"`
		}
		if json.Unmarshal(rec.body.Bytes(), &doc) == nil {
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
		if rec.status == 401 && (route == "me" || route == "csrf" || route == "") {
			return
		}
		logRequestError(r, rec.status, msg, "", "")
	})
}
