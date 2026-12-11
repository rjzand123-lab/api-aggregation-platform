// 本文件由 server.go 按职责拆分而来（原文件超 200 行硬上限）。
package httpsrv

import (
	"aiapigo/internal/app"
	"net/http"
	"strings"
)

// handleV1 /v1 入口
func (s *Server) handleV1(w http.ResponseWriter, r *http.Request) {
	if applyV1CORS(w, r) {
		return
	}
	route := v1Route(r)
	client, ok := s.v1Auth(w, r, route)
	if !ok {
		return
	}

	// 请求来源 IP 快照（2026-12-11）：在**进入任何业务分支之前**放一次，
	// 由故障转移层从 ctx 取出并挂到结果上，四条输出路径写日志时共用同一份。
	//
	// 为什么放在鉴权之后而不是更早：鉴权失败不会写 request_logs，
	// 提前解析只是白算一遍；而 /v1 的三个数据面入口都从下面这个 switch 出去，
	// 放在这里能保证「一个都不漏」。
	r = r.WithContext(app.WithIPInfo(r.Context(),
		app.ResolveIPInfo(r.Header, r.RemoteAddr, s.App)))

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
	clientAPIError(w, "接口不存在: "+route+"（聊天为 /v1/chat/completions，Responses 为 /v1/responses，Anthropic 为 /v1/messages）", 404, "not_found")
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
//
// 两种写法都支持：
//
//	/v1/chat/completions       路径式
//	/v1?route=chat/completions 查询参数式（老客户端）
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
//
// 单独成函数的原因：鉴权发生在路由分派**之前**，此时还不知道客户端用的是
// 哪种协议。但错误体的形状必须与协议匹配——Anthropic 客户端只认顶层
// type:error，给它 OpenAI 形状会抛「unexpected response shape」，
// 用户看到的是一条无法定位的解析错误，而不是「密钥无效」。
//
// 因此按 route 判断协议后再选错误形状，这段判定逻辑集中在这里。
func (s *Server) v1Auth(w http.ResponseWriter, r *http.Request, route string) (*app.Client, bool) {
	key := app.ExtractClientKey(r.Header.Get("Authorization"), r.Header.Get("x-api-key"))
	client := s.App.AuthBearer(key)
	if client != nil {
		// API 权限暂停（内容安全命中，2026-12-09）：不封账号、不删会话。
		//
		// 只拦「发消息」这条链路（2026-12-09 追加）：查模型列表、查余额照常放行。
		// 原因：多数客户端在发消息前先调这两个接口探活「密钥还能不能用」，
		// 那边一失败它就把整次调用判成「密钥无效」，用户看到的提示与真实原因无关。
		//
		// 状态码用 451 而不是 403（同日追加）：401 / 403 是客户端「鉴权失败」
		// 的判定分支，很多客户端直接把它们翻译成「密钥无效 / 无权限」，我们
		// 写的正文文案被整段丢掉。451（因法律或政策原因不可用）不落在任何
		// 客户端的鉴权分支里，它们只能照原样显示 message——这才是「让用户看到
		// 的是触发风控的提示，而不是密钥无效」的唯一办法。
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
//
// 只有这类接口在「API 权限暂停」时被拒绝：它们正是内容安全要拦的目标。
//
// count_tokens 不算：它只在本地估算 token，不产生上游请求。挡掉它只会让
// Anthropic 客户端在发消息之前就拿到 451，用户同样看不到真正原因。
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
		apiErr(w, bodyDecodeMsg(err), bodyDecodeCode(err))
		return
	}
	writeJSON(w, 200, app.AnthropicCountTokensResponse(body))
}
