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
	"aiapigo/internal/app"
	"fmt"
	"log"
	"net/http"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"strings"
	"sync/atomic"
)

// debugOn 调试开关（原子，热路径无锁读取）
var debugOn atomic.Bool

// SetDebug 同步调试开关状态（启动时与后台切换时都要调用）
func SetDebug(on bool) { debugOn.Store(on) }

// DebugEnabled 当前是否开启调试
func DebugEnabled() bool { return debugOn.Load() }

// siteRootForTrim 站点根目录，用于把堆栈里的绝对路径裁成相对路径
//
// 为什么需要：调试开启时堆栈会带上 /www/wwwroot/api.yiqion.cn/internal/... 这样的
// 绝对路径，等于把服务器目录结构告诉每一个能触发 5xx 的人。
// 裁成 internal/httpsrv/xxx.go:120 后，行号、函数名、调用层次全部保留，
// 排查体验没有任何损失，但不再泄露部署路径。
var siteRootForTrim atomic.Value

// SetDebugRoot 启动时登记站点根目录（裁剪堆栈用）
func SetDebugRoot(root string) {
	if root != "" {
		siteRootForTrim.Store(root)
	}
}

// trimStackPaths 把堆栈里的站点绝对路径替换成相对路径
func trimStackPaths(s string) string {
	if s == "" {
		return s
	}
	if root, _ := siteRootForTrim.Load().(string); root != "" {
		s = strings.ReplaceAll(s, root+string(filepath.Separator), "")
		s = strings.ReplaceAll(s, root+"/", "")
		s = strings.ReplaceAll(s, root, "")
	}
	return s
}

// debugAdminOnly 调试详情是否只给管理员看
//
// 语义（与「调试开着」不同）：
//   - debugOn=false        → 谁都不返回调试信息（生产默认）
//   - debugOn=true         → 管理员请求返回完整调试详情；普通用户只拿友好文案
//
// 为什么要有这一层：调试开关打开是为了「管理员自己能排查」，
// 不是让注册进来的普通用户也看到 aiapigo/internal/... 的函数名与行号。
// 早期实现只判断 debugOn，于是任何能触发 5xx 的登录用户都能拿到内部结构。
var debugAdminOnly atomic.Bool

// SetDebugAdminOnly 是否把调试详情限制为管理员可见（启动时按配置决定）
func SetDebugAdminOnly(on bool) { debugAdminOnly.Store(on) }

// DebugAdminOnly 当前是否限制为管理员可见
func DebugAdminOnly() bool { return debugAdminOnly.Load() }

// adminMarkWriter 标记「本次响应来自管理端」的 ResponseWriter 包装
//
// 为什么包 w 而不是给 apiErr 加参数：apiErr 有 248 处调用，
// 逐个补 r 参数既容易漏、又让业务代码变脏。包一层 writer 只需在
// 管理端入口改一处，apiErr 就能通过类型断言知道「这是管理员在看的错误」。
type adminMarkWriter struct {
	http.ResponseWriter
}

// IsAdminResponse 该响应是否来自管理端（apiErr 用它决定是否附调试详情）
func (a *adminMarkWriter) IsAdminResponse() bool { return true }

// markAdminResponse 管理端入口调用，把 w 包成可识别的形式
func markAdminResponse(w http.ResponseWriter) http.ResponseWriter {
	return &adminMarkWriter{ResponseWriter: w}
}

// isAdminWriter 判定响应是否来自管理端
func isAdminWriter(w http.ResponseWriter) bool {
	type adminMarker interface{ IsAdminResponse() bool }
	if m, ok := w.(adminMarker); ok {
		return m.IsAdminResponse()
	}
	return false
}

// debugInfo 采集调用点与堆栈，用于调试响应
//
// skip 从 debugInfo 自身起算的栈帧数，让输出的「文件:行号」落在真正的调用方
// （而不是 debugInfo/apiErr 这些包装层）。
func debugInfo(skip int) map[string]any {
	out := map[string]any{}
	// 调用点（文件:行号）
	if _, file, line, ok := runtime.Caller(skip); ok {
		out["at"] = fmt.Sprintf("%s:%d", trimStackPaths(file), line)
	}
	out["stack"] = trimStackPaths(string(debug.Stack()))
	return out
}

// errDebug 构造调试信息（仅调试开启时返回非空）
//
// 约定：生产环境绝不暴露文件路径与堆栈；只有管理员把调试开关打开后
// 才会带上这些信息，用于「线上出问题但看不到原因」的排查。
//
// 注意：调用方必须先用 debugAllowedAdmin 判断请求者是不是管理员——
// 本函数本身不判断身份，只负责「调试开着就带上信息」。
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
			// 堆栈写进 debug.log（调试浮层要能看到原始错误与调用栈）。
			//
			// 缺陷（2026-11-25 修复）：这里原先只有 `_ = stack`——堆栈被
			// 显式丢弃，只打到了进程 stdout。于是「调试模式的内容列表」
			// 里 panic 类错误永远只有一句「服务器内部错误」，看不到任何
			// 原始信息。用户反馈「不显示原始错误」的两个根因之一。
			//
			// 安全性：堆栈只进 debug.log（本地文件、仅管理员可读），
			// **不放进响应体**——否则任何能触发 panic 的人都能看到内部结构。
			// 这正是原注释想守住的原则，只是实现时把「不返回」误做成了
			// 「也不记录」。
			logRequestError(r, http.StatusInternalServerError,
				"panic: "+app.TruncRunesEllipsis(fmt.Sprint(rec), 500), "", app.TruncRunesEllipsis(stack, 4000))
			writeJSON(w, http.StatusInternalServerError, body)
		}()
		next.ServeHTTP(w, r)
	})
}
