// 用户端 API（/api/user.php?route=...）—— 分发入口。
//
// 对齐 PHP api/user.php + api/user-routes/*：
//
//	route 查询参数分发，POST 写操作必须带 X-CSRF-Token，
//	响应统一 {"ok":true,"data":...} / {"ok":false,"error":"..."}
//
// 文件划分（2026-11-30 表驱动改造后）：
//
//	userapi_handlers.go   —— route → 处理器表（存在性/分发/只读/免登录的唯一权威）
//	userapi_handlerfns.go —— 签名适配器 + 写方法收口
//	userapi_credential.go —— 登录凭据校验
//	本文件                —— 自用模式屏蔽 + 鉴权收口 + 查表分发
//
// 新增接口只在 userapi_handlers.go 加一行，没有第二处要登记。
// 历史教训：改造前「存在性」与「分发」分属两张表，key_limit_update
// 只登了前者、漏了后者，请求落到 default 返回 503
// 「接口尚未迁移到 Go 实现」，而编译器毫无提示。
package httpsrv

import (
	"net/http"
	"strings"

	"aiapigo/internal/app"
)

// handleUserAPI 用户端 API 入口
//
// 顺序即安全边界，不要随意调换：
//
//	自用模式屏蔽 → 路由存在性 → 公开路由 → 会话 → 方法收口 → CSRF → 账号有效性 → 分发
func (s *Server) handleUserAPI(w http.ResponseWriter, r *http.Request) {
	route := strings.TrimSpace(r.URL.Query().Get("route"))

	// 自用模式：被下线的功能一律 404（2026-11-23）
	//
	// 必须放在**任何鉴权判断之前**：这样未登录探测与已登录调用得到的
	// 都是同一个 404，不会因为「未登录返回 401、已登录返回 200」而让人
	// 推断出「这个接口存在，只是需要登录」。
	//
	// 用 404 而非 403：403 表示「存在但无权」，等于承认余额/注册体系还在。
	// 这里直接写 404 而不是走 apiErr：文案形状同为 errBody，但这条路径要求
	// 「隐藏路由」与「不存在的路由」字节级一致，直接写更不容易被别人顺手改动。
	// （apiErr 自 2026-12-07 起已按调用方给的状态码原样输出，不再改写 404。）
	if s.selfUseShrink(r) && app.SelfUseHidesRoute(route) {
		writeJSON(w, 404, errBody{OK: false, Error: "未知接口: " + route})
		return
	}

	entry, ok := userHandlers[route]
	if !ok {
		// 与自用模式隐藏路由**同形状**：两者必须完全一致，否则探测者能
		// 用「哪个返回 404、哪个返回别的状态码」区分出「被隐藏的旧接口」。
		writeJSON(w, 404, errBody{OK: false, Error: "未知接口: " + route})
		return
	}

	// 公开路由：鉴权之前分发（login / register / register_status）。
	// 这两个集合在 userHandlers 里用 pub 标注，不再另立一张表。
	if entry.pub {
		entry.h(s, w, r, route, nil, nil)
		return
	}

	sess, _, ok := s.currentSession(r, "user")
	if !ok {
		apiErr(w, "未登录", 401)
		return
	}
	// 方法收口：写路由必须 POST（只读除外），杜绝 GET 绕过 CSRF
	if !requireWriteMethodRO(w, r, entry.ro) {
		return
	}
	// 写操作必须校验 CSRF
	if !checkCSRF(r, sess) {
		apiErr(w, "CSRF 校验失败，请刷新页面重试", 403)
		return
	}

	user, err := s.App.UserByID(sess.UID)
	if err != nil || user == nil {
		apiErr(w, "账号已失效，请重新登录", 401)
		return
	}

	entry.h(s, w, r, route, sess, user)
}
