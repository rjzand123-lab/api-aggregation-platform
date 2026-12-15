// HTTP 服务：/v1 网关路由、CORS、鉴权、错误成型 + 健康检查。
//
// 2026-12-07 拆分：诊断端点与回环判定移至 debug_endpoint.go，
// intOfAny（通用 map 取值工具）移至 responseutil.go——原文件 207 行混了
// 「路由装配/健康检查」「诊断端点 + 来源判定」「通用取值工具」三种职责。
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
		panic("adminHandlers 只有 " + app.Itoa(n) + " 条路由（应 ≥100），疑似有分表未合并（见 adminapi_handlers.go）")
	}
}

// Handler 返回根 handler
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/v1/", s.handleV1)
	mux.HandleFunc("/v1", s.handleV1)
	mux.HandleFunc("/healthz", s.handleHealth)
	mux.HandleFunc("/debug/sources", s.handleDebugSources)
	// 三个 API 入口。路径不带 .php 后缀：项目已无 PHP，后缀只是历史遗留，
	// 留着会让运维误以为背后有 PHP 进程，也让「这台机器没装 PHP」变成
	// 一个需要解释的问题。旧路径不再注册，请求落到 staticHandler 后由
	// static.go 的 .php 拦截规则回 404（不会把源码吐给浏览器）。
	mux.HandleFunc("/api/user", s.handleUserAPI)
	mux.HandleFunc("/api/admin", s.handleAdminAPI)
	// 公开接口（首页源/模型/价目表 + 代理节点延迟令牌）
	mux.HandleFunc("/api/public", s.handlePublicAPI)
	// 本地用户系统认证接口（对齐 88 认证平台文档）：/api/v1/auth/* 与 /api/v1/apps/self.php
	mux.HandleFunc("/api/v1/auth/", s.handleUserAuthAPI)
	mux.HandleFunc("/api/v1/apps/self.php", s.handleUserAuthAppsSelf)
	// 安装向导：仅在未安装时可用，已安装会 302 到首页。
	// 必须在 "/" 静态托管之前注册，否则会被 static.go 的 /install 屏蔽规则吃掉。
	mux.HandleFunc("/install", s.handleInstall)
	mux.HandleFunc("/install/", s.handleInstall)
	// 全站字号档位（ui-scale.go）：必须在 "/" 静态托管之前注册。
	// mux 对 /ui-scale.css 同时匹配本模式与 "/"，先注册者优先——若写在下面
	// 那行之后，请求会被 staticHandler 接走当成不存在的文件回 404，
	// 前端拿不到 --fs-* 变量，所有字号退回各 CSS 里的兜底值。
	mux.HandleFunc("/ui-scale.css", s.handleUIScaleCSS)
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