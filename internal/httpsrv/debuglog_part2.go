// 本文件由 debuglog.go 按职责拆分而来（原文件超 200 行硬上限）。
package httpsrv

import (
	"bytes"
	"fmt"
	"net/http"
	"os"
	"sort"
	"sync"
	"time"
)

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
