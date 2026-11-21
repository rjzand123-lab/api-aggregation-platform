// HTTP 服务：/v1 网关路由、CORS、鉴权、错误成型。
//
// 与 PHP v1/routes.php + v1/index.php 对齐：
//   - 路由地址固定、精确匹配（不做前缀拼接容忍）
//   - CORS 头固定（Access-Control-Allow-Origin: *）
//   - 鉴权失败一律 401 invalid_api_key
//   - 静态资源与前端页面由同一服务托管（切换后无需 nginx 再指 PHP）
package httpsrv

import (
	"encoding/json"
	"io"
	"net"
	"net/http"
	"strings"

	"aiapigo/internal/app"
	"aiapigo/internal/config"
)

// Server HTTP 服务
type Server struct {
	App    *app.App
	Static string // 静态资源根目录（前端 html/js/css）

	sess *sessionStore // 会话存储（管理端/用户端共用，按 Kind 区分）
}

// New 构造
func New(a *app.App, staticRoot string) *Server {
	s := &Server{App: a, Static: staticRoot, sess: newSessionStore()}
	// 让包级错误路径（recoverPanic / apiErr 等）也能落到 debug.log
	RegisterErrLogger(s)
	return s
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
	return recoverPanic(debugCapture(securityHeaders(mux)))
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

// handleV1 /v1 入口
func (s *Server) handleV1(w http.ResponseWriter, r *http.Request) {
	// CORS：与 PHP cors_headers() 一致
	h := w.Header()
	h.Set("Access-Control-Allow-Origin", "*")
	h.Set("Access-Control-Allow-Headers", "Authorization, Content-Type, x-api-key, anthropic-version")
	h.Set("Access-Control-Allow-Methods", "POST, GET, OPTIONS")
	if r.Method == http.MethodOptions {
		w.WriteHeader(http.StatusNoContent)
		return
	}

	route := strings.ToLower("/" + strings.Trim(strings.TrimPrefix(r.URL.Path, "/v1"), "/"))
	if route == "/" {
		route = "/" + strings.ToLower(strings.Trim(r.URL.Query().Get("route"), "/"))
		if route == "/" {
			route = "/"
		}
	}

	// 鉴权
	key := app.ExtractClientKey(r.Header.Get("Authorization"), r.Header.Get("x-api-key"))
	client := s.App.AuthBearer(key)
	if client == nil {
		clientAPIError(w, "无效的 API 密钥：请在 Authorization 头使用 Bearer 格式，或在 x-api-key 头中携带密钥", 401, "invalid_api_key")
		return
	}

	switch route {
	case "/models":
		s.handleModels(w, r, client)
		return
	case "/user/balance":
		s.handleBalance(w, r, client)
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
	clientAPIError(w, "接口不存在: "+route, 404, "not_found")
}

// handleModels /v1/models
func (s *Server) handleModels(w http.ResponseWriter, r *http.Request, c *app.Client) {
	prefer := "chat"
	if strings.EqualFold(strOf(c.Key, "prefer"), "coding") {
		prefer = "coding"
	}
	rows := s.App.ModelsList(c.KeyType, c.UserID, &c.TierMask, prefer)
	// 诊断：源数量与模型数量同时暴露（排查「列表比 PHP 少」时第一眼就能定位）
	h := w.Header()
	h.Set("X-Sources", itoa(len(s.App.SourcesForUser(c.UserID))))
	h.Set("X-Models", itoa(len(rows)))
	writeJSON(w, 200, map[string]any{"object": "list", "data": rows})
}

// handleBalance /v1/user/balance（DeepSeek 兼容形状）
func (s *Server) handleBalance(w http.ResponseWriter, r *http.Request, c *app.Client) {
	userID := app.BillingUserID(c)
	balance := 0.0
	if userID > 0 {
		if u, err := s.App.UserByID(userID); err == nil && u != nil {
			balance = floatOfAny(u["balance"])
		}
	}
	writeJSON(w, 200, map[string]any{
		"is_available": balance > 0,
		"balance_infos": []any{
			map[string]any{
				"currency":          "CNY",
				"total_balance":     app.FmtMoney(balance, 2),
				"granted_balance":   "0.00",
				"topped_up_balance": app.FmtMoney(balance, 2),
			},
		},
	})
}

func (s *Server) handleCountTokens(w http.ResponseWriter, r *http.Request, c *app.Client) {
	body, err := decodeJSONBody(r)
	if err != nil {
		clientAPIError(w, "请求体必须是合法的 JSON", 400, "invalid_request_error")
		return
	}
	writeJSON(w, 200, app.AnthropicCountTokensResponse(body))
}

// ---------------------------------------------------------------- 工具

// 错误响应体（OpenAI 兼容形状）
//
// 用结构体而非 map：Go 的 json.Marshal 对 map 按键名字母序输出，
// 而 PHP 保持定义顺序。用 map 会让响应变成 code/message/type，
// 与 PHP 的 message/type/code 字节不同（语义等价，但字节对拍会失败，
// 且严格依赖键序的客户端会出问题）。结构体字段按声明顺序序列化，与 PHP 一致。
type errorBody struct {
	Message string `json:"message"`
	Type    string `json:"type"`
	Code    int    `json:"code"`
}

type errorResponse struct {
	Error errorBody `json:"error"`
}

// writeJSON 输出 JSON 响应
func writeJSON(w http.ResponseWriter, code int, v any) {
	b, err := json.Marshal(v)
	if err != nil {
		http.Error(w, `{"error":{"message":"内部错误","type":"internal_server_error"}}`, 500)
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(code)
	w.Write(b)
}

// clientAPIError 客户端错误响应（OpenAI 兼容形状）
//
// 键序与 PHP client_api_error 一致：message → type → code
func clientAPIError(w http.ResponseWriter, msg string, code int, typ string) {
	writeJSON(w, code, errorResponse{
		Error: errorBody{Message: msg, Type: typ, Code: code},
	})
}

func decodeJSONBody(r *http.Request) (map[string]any, error) {
	raw, err := io.ReadAll(io.LimitReader(r.Body, 64<<20))
	if err != nil {
		return nil, err
	}
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		return nil, err
	}
	return m, nil
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	neg := n < 0
	if neg {
		n = -n
	}
	var b [20]byte
	i := len(b)
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	if neg {
		i--
		b[i] = '-'
	}
	return string(b[i:])
}

func strOf(m map[string]any, k string) string {
	v, ok := m[k]
	if !ok || v == nil {
		return ""
	}
	if s, ok := v.(string); ok {
		return s
	}
	return ""
}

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
		next.ServeHTTP(w, r)
	})
}
