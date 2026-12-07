// HTTP 服务：/v1 网关路由、CORS、鉴权、错误成型。
//
// 与 PHP v1/routes.php + v1/index.php 对齐：
//   - 路由地址固定、精确匹配（不做前缀拼接容忍）
//   - CORS 头固定（Access-Control-Allow-Origin: *）
//   - 鉴权失败一律 401 invalid_api_key
//   - 静态资源与前端页面由同一服务托管（切换后无需 nginx 再指 PHP）
package httpsrv

import (
	"aiapigo/internal/app"
	"aiapigo/internal/config"
	"net"
	"net/http"
	"os"
	"sync"
)

// Server HTTP 服务
type Server struct {
	App    *app.App
	Static string // 静态资源根目录（前端 html/js/css）

	sess *sessionStore // 会话存储（管理端/用户端共用，按 Kind 区分）

	// 调试日志常驻写句柄（见 debuglog.go AppendDebugLog）。
	// 不再每条日志 open/close 一次；按大小轮转，并发由 debugMu 串行化。
	debugMu   sync.Mutex
	debugFile *os.File
	debugSize int64
}

// New 构造
func New(a *app.App, staticRoot string) *Server {
	assertAdminRoutes()
	s := &Server{App: a, Static: staticRoot, sess: newSessionStore()}
	// 让包级错误路径（recoverPanic / apiErr 等）也能落到 debug.log
	RegisterErrLogger(s)
	return s
}

// assertAdminRoutes 管理端路由表启动自检（fail fast）。
//
// 为什么不在 init() 里做：分表各自在 init() 里合并（谁来定义表谁负责注册），
// 而 init 的执行顺序由文件名字典序决定，任何一处 init 都看不到「全部合并
// 完成」的状态。New() 是进程启动必经之路，跑完它才开始接受请求，此时所有
// init 都已执行完毕，是唯一安全的校验点。
//
// 下限 100 的依据：主表约 30 条、分表合计 120+ 条，全表 150+。跌破 100 只
// 可能是某张分表没被合并——2026-11-30 的线上事故正是如此：part2 的 123 条
// 管理端路由从未合并进 adminHandlers，管理后台每个页面都回 404「未知接口」，
// 而编译、启动全无报错。
//
// 维护规则：新增/删除个别路由不用改这个数字；只有当全表真降到 100 以下
// （一次性删掉 50 多条）才需要同步下调。
func assertAdminRoutes() {
	if n := len(adminHandlers); n < 100 {
		panic("adminHandlers 只有 " + itoa(n) + " 条路由（应 ≥100），疑似有分表未合并（见 adminapi_handlers.go）")
	}
}

// Handler 返回根 handler
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/v1/", s.handleV1)
	mux.HandleFunc("/v1", s.handleV1)
	mux.HandleFunc("/healthz", s.handleHealth)
	mux.HandleFunc("/debug/sources", s.handleDebugSources)
	mux.HandleFunc("/api/user.php", s.handleUserAPI)
	mux.HandleFunc("/api/admin.php", s.handleAdminAPI)
	// 公开接口（首页源/模型/价目表 + 代理节点延迟令牌）
	mux.HandleFunc("/api/public.php", s.handlePublicAPI)
	// 安装向导：仅在未安装时可用，已安装会 302 到首页。
	// 必须在 "/" 静态托管之前注册，否则会被 static.go 的 /install 屏蔽规则吃掉。
	mux.HandleFunc("/install", s.handleInstall)
	mux.HandleFunc("/install/", s.handleInstall)
	// 其余交给静态托管（index.html / static / user / admin 等目录）
	mux.Handle("/", s.staticHandler())
	// 统一套安全响应头（PHP 侧一直有，Go 复刻时漏了）
	// 再套 panic 兜底：Go 默认 recover 后直接断连接，客户端拿不到 JSON 也留不下日志
	return recoverPanic(debugCapture(securityHeaders(bodyLimit(mux))))
}

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	dbOK := true
	if _, err := s.App.DB.Query("SELECT 1"); err != nil {
		dbOK = false
	}
	redisOK := s.App.Redis.Ping() == nil
	healthy := dbOK && redisOK

	// 配置漂移检测：config.php 在进程启动后被改过 → 进程仍在用旧配置。
	//
	// 为什么放进健康检查：配置只在启动时读一次（config.Load 的 sync.Once），
	// 改文件不重启不生效，而「不生效」在业务侧表现为功能莫名异常
	// （曾经连错库，登录一直报密码错误）。这里给出可观测信号，
	// 且刻意**不影响 healthy**：配置漂移不代表当前不可用，
	// 贸然回 503 会把正常流量摘掉，只在字段里如实标注。
	diskFP := config.FileFingerprint(s.App.Cfg.Root)
	configStale := diskFP != "" && diskFP != s.App.Cfg.Fingerprint

	// 状态码必须反映健康状况：早期一律返回 200，监控/负载均衡会把
	// 「DB 已挂」判为健康而继续打流量，故障被掩盖到用户侧才暴露。
	// 这里 DB 或 Redis 任一不可用 → 503。
	code := http.StatusOK
	if !healthy {
		code = http.StatusServiceUnavailable
	}
	writeJSON(w, code, map[string]any{
		"ok":    healthy,
		"db":    dbOK,
		"redis": redisOK,
		// db_name 与 config_stale 是这次故障后补的可观测字段：
		// 出问题时第一眼就能看出「连的是哪个库」「配置是不是改过没重启」。
		"db_name":      s.App.Cfg.DB.Name,
		"config_stale": configStale,
	})
}

// handleDebugSources 仅本机可用的诊断端点：列出当前生效源与其模型（排查「列表比 PHP 少」）
//
// 判定口径（全地址监听后必须成立）：
//   - 直连：RemoteAddr 必须是回环
//   - 经反向代理：RemoteAddr 会是 127.0.0.1（nginx 与本服务同机），
//     单看 RemoteAddr 会把公网流量当成「本机」，内部结构就泄露了。
//     因此只要出现任何转发头（X-Real-IP / X-Forwarded-For / Forwarded），
//     就改为按解析出的真实客户端 IP 判定，非回环一律 404。
func (s *Server) handleDebugSources(w http.ResponseWriter, r *http.Request) {
	if !s.isLoopbackRequest(r) {
		http.NotFound(w, r)
		return
	}
	rows := s.App.SourcesEnabled()
	out := make([]map[string]any, 0, len(rows))
	for _, src := range rows {
		out = append(out, map[string]any{
			"id":     intOfAny(src, "id"),
			"name":   strOf(src, "name"),
			"tier":   intOfAny(src, "tier"),
			"models": strOf(src, "models"),
			"caps":   len(s.App.SourceCaps(intOfAny(src, "id"))),
		})
	}
	writeJSON(w, 200, map[string]any{"count": len(out), "sources": out})
}

// isLoopbackRequest 判断请求是否真正来自本机。
//
// 为什么不能只看 RemoteAddr：服务改成 0.0.0.0 全地址监听后，nginx 反向代理
// 转进来的公网请求 RemoteAddr 同样是 127.0.0.1，只看它等于对本机以外的
// 所有人放行诊断端点。
//
// 判定：回环直连 **且** 不带任何转发头。带转发头就说明经过了代理，
// 来源已不可信，一律拒绝。
//
// 这里刻意不调 app.ResolveClientIP：它在 cdn_mode=off（默认）时会直接返回
// RemoteAddr，也就是 nginx 的 127.0.0.1，反而把代理请求判成本机——那正是
// 要防的泄露路径。诊断端点只服务本机运维，宁严勿宽。
func (s *Server) isLoopbackRequest(r *http.Request) bool {
	if hasForwardHeaders(r.Header) {
		return false
	}
	return isLoopbackIP(app.IPNormalize(r.RemoteAddr))
}

// hasForwardHeaders 是否携带任何反代转发头
func hasForwardHeaders(h http.Header) bool {
	return h.Get("X-Real-IP") != "" ||
		h.Get("X-Forwarded-For") != "" ||
		h.Get("Forwarded") != "" ||
		h.Get("CF-Connecting-IP") != ""
}

// isLoopbackIP 是否为回环地址（含 IPv6 ::1）
func isLoopbackIP(ip string) bool {
	if ip == "" {
		return false
	}
	parsed := net.ParseIP(ip)
	if parsed == nil {
		return false
	}
	return parsed.IsLoopback()
}

func intOfAny(m map[string]any, k string) int {
	v, ok := m[k]
	if !ok || v == nil {
		return 0
	}
	switch x := v.(type) {
	case int64:
		return int(x)
	case int:
		return x
	case float64:
		return int(x)
	case string:
		// 关键：DECIMAL/DECIMAL 聚合（SUM/AVG/ROUND）在 MySQL 文本协议里是 decimal 类型，
		// 驱动为保证精度还原为 string。只判 int64 会让所有 SUM/COUNT 结果读成 0
		// （dashboard 的 today_tokens/avg_ms 就曾因此恒为 0）。
		return app.AtoiSafe(x)
	case []byte:
		return app.AtoiSafe(string(x))
	}
	return 0
}
