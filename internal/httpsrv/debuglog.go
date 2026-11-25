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
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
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
