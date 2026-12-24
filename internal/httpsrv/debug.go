// 调试开关与错误详情输出（横切基础设施）。
// 调试开启时所有页面统一输出原始错误；用包级原子变量避免热路径查库，
// apiErr/writeJSON 等包级函数才能直接判定；状态来自启动配置与后台开关两处。
// 对齐 PHP debug_enabled() 语义，调试信息统一塞进 JSON 的 debug 字段。
// 详细决策记录已移入知识库与提交说明。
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

// siteRootForTrim 站点根目录，用于把堆栈里的绝对路径裁成相对路径。
// 不裁剪会把服务器目录结构暴露给任何能触发 5xx 的人；裁剪后保留
// 行号、函数名与调用层次，排查体验不损失。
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

// debugAdminOnly 调试详情是否只给管理员看：
// debugOn=false 谁都不返回；debugOn=true 仅管理员拿完整详情，普通用户只拿友好文案。
// 防止打开调试开关后任何能触发 5xx 的登录用户都看到内部文件与函数名。
// 详细决策记录已移入知识库与提交说明。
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

// errDebug 构造调试信息（仅调试开启时返回非空）。
// 调用方必须先用 debugAllowedAdmin 判断请求者是否管理员；本函数不判断身份。
// 生产环境绝不暴露文件路径与堆栈，仅调试开启时用于线上排查。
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

// recoverPanic 兜住 handler 里的 panic。
// Go 的 net/http 默认 recover 后直接断连接，客户端拿不到 JSON 也无日志；
// 这里统一写带堆栈的日志并按路径输出协议错误 500（不向响应体泄露堆栈）。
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
			// 堆栈写进 debug.log（调试浮层要能看到原始错误与调用栈）；
			// 只进本地文件，不放进响应体，避免可触发 panic 的人看到内部结构。
			// 详细决策记录已移入知识库与提交说明。
			logRequestError(r, http.StatusInternalServerError,
				"panic: "+app.TruncRunesEllipsis(fmt.Sprint(rec), 500), "", app.TruncRunesEllipsis(stack, 4000))
			// 错误形状按请求路径定：/v1/messages → Anthropic，其余 /v1/* → OpenAI，
			// 非 /v1（管理端/用户端/静态）保持平台形状。
			writeProtocolError(w, r, http.StatusInternalServerError, "internal_server_error", "", "服务器内部错误")
		}()
		next.ServeHTTP(w, r)
	})
}
