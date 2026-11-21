// 调试开关与错误详情输出（横切基础设施）。
//
// 规则要求：调试开关打开后，**所有页面统一输出原始错误信息**
// （文件:行号 / 原因 / 堆栈），生产默认关闭。
//
// 为什么用包级原子变量而不是每次都查库/settings：
//   - 错误路径是热路径（每个 4xx/5xx 都会走），一次查库会拖慢失败响应
//   - apiErr / writeJSON 是包级函数，拿不到 *App；包级状态让它们能直接判定
//
// 状态来源（两处写入，任一为真即调试开启）：
//  1. 启动时 config.php 的 debug 段（App.Cfg.Debug）
//  2. 后台按钮切换（App.SetRuntimeDebug 落库后立刻同步到这里）
//
// 对齐 PHP common/debug.php 的 debug_enabled() 语义，但 Go 侧没有 HTML 浮层，
// 调试信息统一塞进 JSON 响应的 debug 字段（API 客户端可直接看到）。
package httpsrv

import (
	"fmt"
	"log"
	"net/http"
	"runtime"
	"runtime/debug"
	"sync/atomic"
)

// debugOn 调试开关（原子，热路径无锁读取）
var debugOn atomic.Bool

// SetDebug 同步调试开关状态（启动时与后台切换时都要调用）
func SetDebug(on bool) { debugOn.Store(on) }

// DebugEnabled 当前是否开启调试
func DebugEnabled() bool { return debugOn.Load() }

// debugInfo 采集调用点与堆栈，用于调试响应
//
// skip 从 debugInfo 自身起算的栈帧数，让输出的「文件:行号」落在真正的调用方
// （而不是 debugInfo/apiErr 这些包装层）。
func debugInfo(skip int) map[string]any {
	out := map[string]any{}
	// 调用点（文件:行号）
	if _, file, line, ok := runtime.Caller(skip); ok {
		out["at"] = fmt.Sprintf("%s:%d", file, line)
	}
	out["stack"] = string(debug.Stack())
	return out
}

// errDebug 构造调试信息（仅调试开启时返回非空）
//
// 约定：生产环境绝不暴露文件路径与堆栈；只有管理员把调试开关打开后
// 才会带上这些信息，用于「线上出问题但看不到原因」的排查。
func errDebug(raw string) map[string]any {
	if !debugOn.Load() {
		return nil
	}
	dbg := debugInfo(3)
	if raw != "" {
		dbg["raw"] = raw
	}
	return dbg
}

// logErr 错误日志（无论调试是否开启都要写：生产环境排查的唯一线索）
func logErr(scope string, r *http.Request, msg string, raw error) {
	path := ""
	if r != nil {
		path = r.URL.RequestURI()
	}
	if raw != nil {
		log.Printf("[%s] %s %s: %s (raw: %v)", scope, r.Method, path, msg, raw)
		return
	}
	log.Printf("[%s] %s %s: %s", scope, r.Method, path, msg)
}

// recoverPanic 兜住 handler 里的 panic
//
// Go 的 net/http 默认会 recover 并关闭连接，客户端只看到「连接被重置」，
// 既没有 JSON 错误体也没有日志可查。这里统一兜住：
//   - 始终写一条带堆栈的日志（生产排查的唯一线索）
//   - 返回 JSON 500；调试开启时附带堆栈
func recoverPanic(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			rec := recover()
			if rec == nil {
				return
			}
			// 客户端主动断开不算服务端故障，Go 会以 panic 形式抛出
			if rec == http.ErrAbortHandler {
				panic(rec)
			}
			stack := string(debug.Stack())
			log.Printf("[panic] %s %s: %v\n%s", r.Method, r.URL.RequestURI(), rec, stack)
			body := map[string]any{
				"ok":    false,
				"error": "服务器内部错误",
			}
			if debugOn.Load() {
				body["debug"] = map[string]any{
					"raw":   fmt.Sprint(rec),
					"stack": stack,
				}
			}
			writeJSON(w, http.StatusInternalServerError, body)
		}()
		next.ServeHTTP(w, r)
	})
}
