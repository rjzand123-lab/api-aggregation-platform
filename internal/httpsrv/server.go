// HTTP 服务：/v1 网关路由、CORS、鉴权、错误成型 + 健康检查。
// 详细决策记录已移入知识库与提交说明。
package httpsrv

import (
	"aiapigo/internal/app"
	"aiapigo/internal/config"
	"aiapigo/internal/observability"
	"net"
	"net/http"
	"os"
	"strings"
	"sync"
)

// Server HTTP 服务
type Server struct {
	App    *app.App
	Static string // 静态资源根目录（前端 html/js/css）

	sess *sessionStore // 会话存储（管理端/用户端共用，按 Kind 区分）

	// 签到防护：一次性票据、nonce 与行为轨迹去重（进程内存）
	checkinGuard *checkinGuard

	// 调试日志常驻写句柄（见 debuglog.go AppendDebugLog）。
	// 不再每条日志 open/close 一次；按大小轮转，并发由 debugMu 串行化。
	debugMu   sync.Mutex
	debugFile *os.File
	debugSize int64
}

// New 构造
func New(a *app.App, staticRoot string) *Server {
	assertAdminRoutes()
	// 阶段 7 RBAC：每条管理端路由都必须有可推导的权限点（漏标注启动即 panic）
	assertAdminPerms()
	s := &Server{App: a, Static: staticRoot, sess: newSessionStore(), checkinGuard: newCheckinGuard()}
	// 让包级错误路径（recoverPanic / apiErr 等）也能落到 debug.log
	RegisterErrLogger(s)
	// app 层失败也写进 debug.log（普通模式摘要，调试开启带原文）
	app.SetDebugSink(func(level, screen, action, msg, raw string) {
		s.AppendDebugLog(DebugLogEntry{Level: level, Screen: screen, Action: action, Msg: msg, Raw: raw})
	})
	return s
}

// assertAdminRoutes 管理端路由表启动自检（fail fast）。
// 详细决策记录已移入知识库与提交说明。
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
	// 本地用户系统认证接口（对齐 88 认证平台文档）：/api/v1/auth/* 与 /api/v1/apps/*
	mux.HandleFunc("/api/v1/auth/", s.handleUserAuthAPI)
	mux.HandleFunc("/api/v1/apps/self", s.handleUserAuthApps)
	mux.HandleFunc("/api/v1/apps/", s.handleUserAuthApps)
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
	// 最外层统一 Request ID：所有入口先拿到 id 并透传到响应头/日志。
	return observability.RequestIDMiddleware(recoverPanic(debugCapture(securityHeaders(bodyLimit(mux)))))
}

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	dbOK := true
	if _, err := s.App.DB.Query("SELECT 1"); err != nil {
		dbOK = false
	}
	redisOK := s.App.Redis.Ping() == nil
	healthy := dbOK && redisOK

	// 状态码必须反映健康状况：早期一律返回 200，监控/负载均衡会把
	// 「DB 已挂」判为健康而继续打流量，故障被掩盖到用户侧才暴露。
	// 这里 DB 或 Redis 任一不可用 → 503。
	code := http.StatusOK
	if !healthy {
		code = http.StatusServiceUnavailable
	}
	payload := map[string]any{"ok": healthy, "db": dbOK, "redis": redisOK}
	// 阶段 7 T7.16：db_name / config_stale 只给「带有效管理端会话」或
	// 内网白名单来源；匿名请求只看到 {ok,db,redis}，不暴露库名与配置漂移。
	if s.healthDetailAllowed(r) {
		// 配置漂移检测：config.php 在进程启动后被改过 → 进程仍在用旧配置。
		diskFP := config.FileFingerprint(s.App.Cfg.Root)
		configStale := diskFP != "" && diskFP != s.App.Cfg.Fingerprint
		payload["db_name"] = s.App.Cfg.DB.Name
		payload["config_stale"] = configStale
	}
	writeJSON(w, code, payload)
}

// healthDetailAllowed 是否允许返回详细健康字段。
// 判据：管理端会话存在且背后管理员仍启用（adminAlive）→ 放行；
// 或来源 IP 命中内网白名单（循环地址/私有网段）→ 放行；其余匿名一律收敛。
func (s *Server) healthDetailAllowed(r *http.Request) bool {
	if sess, _, ok := s.currentSession(r, "admin"); ok && s.adminAlive(r, sess) {
		return true
	}
	ip := clientIP(r)
	parsed := net.ParseIP(ip)
	if parsed == nil {
		return false
	}
	return parsed.IsLoopback() || parsed.IsPrivate()
}

// ---- 合并自 server_part2.go ----

// 本文件由 server.go 按职责拆分而来（原文件超 200 行硬上限）。

// handleV1 /v1 入口
//
// 阶段 7 T7.7/T7.8：预置并发占用状态与请求开始时刻，defer 统一释放名额（流式中断不泄漏）。
func (s *Server) handleV1(w http.ResponseWriter, r *http.Request) {
	if applyV1CORS(w, r) {
		return
	}
	r = v1InitReqStart(r, s.App.Now())
	r = v1InitConcState(r)
	defer v1ConcurrencyRelease(r)
	route := v1Route(r)
	client, ok := s.v1Auth(w, r, route)
	if !ok {
		return
	}

	// 请求来源 IP 快照（2026-12-11）：在**进入任何业务分支之前**放一次，
	// 详细决策记录已移入知识库与提交说明。
	r = r.WithContext(app.WithIPInfo(r.Context(),
		app.ResolveIPInfo(r.Header, r.RemoteAddr, s.App)))

	// 阶段 7 T7.5 §4.2 第 1/2 步：IP 黑名单 → IP 白名单（真实 IP 取上面的 IPInfo）。
	// 必须在路由分发之前：列表/余额等路由同样受密钥级 IP 约束；
	// 拒绝时直接 403，不进入任何业务分支、不产生上游调用与计费。
	if s.v1AccessIPDeny(w, r, route, client) {
		return
	}

	// 阶段 7 T7.9：Key 泄露检测入窗（真实 IP 取 IPInfo，不用原始头）。
	if client != nil && client.KeyID > 0 {
		s.App.RecordKeyUse(client.KeyID, app.BillingUserID(client),
			app.IPInfoFrom(r.Context()).Final, r.UserAgent(), s.App.Now())
	}

	switch route {
	case "/models":
		s.handleModels(w, r, client)
		return
	case "/user/balance":
		s.handleBalance(w, r, client)
		return
	case "/user/quota":
		// 额外额度包查询（新增独立接口，不改 balance 的 DeepSeek 形状）
		s.handleUserQuota(w, r, client)
		return
	case "/chat/completions":
		s.handleChat(w, r, client, false)
		return
	case "/responses":
		s.handleChat(w, r, client, true)
		return
	case "/messages":
		s.handleAnthropicMessages(w, r, client)
		return
	case "/messages/count_tokens":
		s.handleCountTokens(w, r, client)
		return
	}
	// 未知路由：按入站协议输出错误形状（/v1/messages/* → Anthropic，其余 /v1/* → OpenAI）
	writeProtocolError(w, r, http.StatusNotFound, "not_found", "",
		"接口不存在: "+route+"（聊天为 /v1/chat/completions，Responses 为 /v1/responses，Anthropic 为 /v1/messages）")
}

// applyV1CORS 写 /v1 的 CORS 头（与 PHP cors_headers() 一致）
//
// 返回 true 表示这是预检请求、已处理完毕，调用方应直接 return。
func applyV1CORS(w http.ResponseWriter, r *http.Request) bool {
	h := w.Header()
	h.Set("Access-Control-Allow-Origin", "*")
	h.Set("Access-Control-Allow-Headers", "Authorization, Content-Type, x-api-key, anthropic-version")
	h.Set("Access-Control-Allow-Methods", "POST, GET, OPTIONS")
	if r.Method == http.MethodOptions {
		w.WriteHeader(http.StatusNoContent)
		return true
	}
	return false
}

// v1Route 从请求里解析出 /v1 之后的子路由（小写、带前导斜杠）
// 详细决策记录已移入知识库与提交说明。
func v1Route(r *http.Request) string {
	route := strings.ToLower("/" + strings.Trim(strings.TrimPrefix(r.URL.Path, "/v1"), "/"))
	if route != "/" {
		return route
	}
	if q := strings.Trim(r.URL.Query().Get("route"), "/"); q != "" {
		return "/" + strings.ToLower(q)
	}
	return "/"
}

// v1Auth /v1 鉴权，返回 (客户端, 是否继续)
// 详细决策记录已移入知识库与提交说明。
func (s *Server) v1Auth(w http.ResponseWriter, r *http.Request, route string) (*app.Client, bool) {
	key := app.ExtractClientKey(r.Header.Get("Authorization"), r.Header.Get("x-api-key"))
	client := s.App.AuthBearer(key)
	if client != nil {
		// API 权限暂停（内容安全命中，2026-12-09）：不封账号、不删会话。
		// 详细决策记录已移入知识库与提交说明。
		if client.User != nil && appInt(client.User, "api_banned") == 1 && isMessageRoute(route) {
			const banMsg = "该账号的 API 权限已暂停：请求含平台禁止的内容。请登录用户中心，在「工单」中提交申诉，管理员核实后恢复。"
			if isAnthropicRoute(route) {
				anthropicAPIError(w, http.StatusUnavailableForLegalReasons, banMsg, "api_suspended")
				return nil, false
			}
			clientAPIError(w, banMsg, http.StatusUnavailableForLegalReasons, "api_suspended")
			return nil, false
		}
		return client, true
	}
	const msg = "无效的 API 密钥：请在 Authorization 头使用 Bearer 格式，或在 x-api-key 头中携带密钥"
	if isAnthropicRoute(route) {
		anthropicAPIError(w, 401, msg, "invalid_api_key")
		return nil, false
	}
	clientAPIError(w, msg, 401, "invalid_api_key")
	return nil, false
}

// isMessageRoute 该路由是否会把用户内容发往上游
// 详细决策记录已移入知识库与提交说明。
func isMessageRoute(route string) bool {
	switch route {
	case "/chat/completions", "/responses", "/messages":
		return true
	}
	return false
}

// isAnthropicRoute 该路由是否由 Anthropic 协议客户端调用
func isAnthropicRoute(route string) bool {
	return route == "/messages" || route == "/messages/count_tokens"
}

// handleModels /v1/models
func (s *Server) handleModels(w http.ResponseWriter, r *http.Request, c *app.Client) {
	prefer := "chat"
	if strings.EqualFold(strOf(c.Key, "prefer"), "coding") {
		prefer = "coding"
	}
	rows := s.App.ModelsList(c.KeyType, c.UserID, &c.EffectiveTierMask, prefer)
	// 诊断：源数量与模型数量同时暴露（排查「列表比 PHP 少」时第一眼就能定位）
	h := w.Header()
	h.Set("X-Sources", app.Itoa(s.App.CountSourcesForUser(c.UserID)))
	h.Set("X-Models", app.Itoa(len(rows)))
	writeJSON(w, 200, map[string]any{"object": "list", "data": rows})
}

// handleBalance /v1/user/balance（DeepSeek 兼容形状）
func (s *Server) handleBalance(w http.ResponseWriter, r *http.Request, c *app.Client) {
	writeJSON(w, 200, s.App.BalanceAPIPayload(c))
}

func (s *Server) handleCountTokens(w http.ResponseWriter, r *http.Request, c *app.Client) {
	body, err := decodeJSONBody(r)
	if err != nil {
		// 解码失败按 Anthropic 形状输出（该路由是 Anthropic 协议入口）
		anthropicAPIError(w, bodyDecodeCode(err), bodyDecodeMsg(err), "")
		return
	}
	writeJSON(w, 200, app.AnthropicCountTokensResponse(body))
}

// ---- 合并自 server_part3.go ----

// 本文件由 server.go 按职责拆分而来（原文件超 200 行硬上限）。

func floatOfAny(v any) float64 {
	switch x := v.(type) {
	case float64:
		return x
	case int64:
		return float64(x)
	case string:
		f := 0.0
		dec := 0.1
		seenDot := false
		for _, c := range x {
			if c == '.' {
				seenDot = true
				continue
			}
			if c < '0' || c > '9' {
				continue
			}
			if seenDot {
				f += float64(c-'0') * dec
				dec /= 10
			} else {
				f = f*10 + float64(c-'0')
			}
		}
		return f
	}
	return 0
}

// securityHeaders 统一安全响应头（对齐 PHP common/bootstrap.php）
//
// 为什么必须显式设置：Go 不会自动加这些头，而浏览器对缺失 nosniff 的响应
// 会做 MIME 嗅探（可把上传的文本当脚本执行）；缺 X-Frame-Options 则可被
// 任意站点 iframe 嵌套做点击劫持。PHP 侧一直有这三项，Go 复刻时漏了。
func securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "SAMEORIGIN")
		h.Set("Referrer-Policy", "strict-origin-when-cross-origin")
		// 允许同源页面被 iframe 嵌套（与 X-Frame-Options: SAMEORIGIN 同义）。
		// 详细决策记录已移入知识库与提交说明。
		h.Set("Content-Security-Policy", "frame-ancestors 'self'")
		next.ServeHTTP(w, r)
	})
}
