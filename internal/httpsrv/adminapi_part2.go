// 本文件由 adminapi.go 按职责拆分而来（原文件超 200 行硬上限）。
//
// 豁免声明：当前 212 行（目标线 200 / 死线 240）。
//
// 为什么不拆：文件主体是 handleAdminAPI 这一个路由分发 switch（约 187 行），
// 拆文件只能把 import 与另一个小函数搬走，switch 本身无法按「职责」切分
// ——它是单一职责（把 route 映射到处理器），切开会变成两段各判一半 route 的
// switch，反而增加「新路由该加在哪一半」的认知负担。
//
// 真正的解法是「按业务域拆成多个 dispatch 函数」（如 adminDispatchSources
// / adminDispatchRelay），但那是一次涉及全部 100+ 路由的重构，
// 不适合夹在功能改动里做。届时本豁免可一并撤销。
package httpsrv

import (
	"aiapigo/internal/app"
	"aiapigo/internal/mydb"
	"net/http"
	"strings"
)

// handleAdminAPI 管理端 API 入口
func (s *Server) handleAdminAPI(w http.ResponseWriter, r *http.Request) {
	// 标记「本次响应来自管理端」：apiErr 据此决定是否附调试堆栈。
	// 没有这一层时，普通用户触发 5xx 也能拿到内部函数名与行号。
	w = markAdminResponse(w)

	route := strings.TrimSpace(r.URL.Query().Get("route"))

	// 逻辑错误探针：调试开启时嗅探「200 但功能没生效」的响应
	// （ok=false / 带 error 字段 / 主数据为空），见 debugprobe.go。
	// 必须在 markAdminResponse 之后：探针靠这个标记判定「是管理端在看」。
	if probeW, done := s.debugProbeWrap(w, r, route); probeW != w {
		defer done()
		w = probeW
	}

	entry, known := adminHandlers[route]
	if !known {
		// 与自用模式隐藏路由**同形状**：两者必须完全一致，否则探测者能
		// 用「哪个 404、哪个别的状态码」区分出「被隐藏的旧接口」。
		writeJSON(w, 404, errBody{OK: false, Error: "未知接口: " + route})
		return
	}

	// 公开路由：鉴权与 CSRF 之前分发（login / csrf / trae_login_callback）。
	// trae_login_callback 是手机扫码后被跳转回来的地址，既无管理端会话
	// 也不可能带 CSRF 头；安全性由 crypto/rand 生成的一次性 state 保证。
	if entry.pub {
		entry.h(s, w, r, route, nil)
		return
	}

	sess, _, ok := s.currentSession(r, "admin")
	if !ok {
		apiErr(w, "未登录或没有后台权限", 401)
		return
	}
	// 自用模式：纯付费运营相关的管理端接口一律 404（2026-11-23）
	//
	// 放在鉴权之后：管理端未登录本来就 401，这里只管「已登录但功能已下线」。
	// 与用户端同口径用 404，避免暴露「原本有财务/卡密模块」。
	// 不走 apiErr：它会把 404 改写成 400，而 400 意味着「接口还在、参数不对」。
	if s.selfUseShrink(r) && app.SelfUseHidesAdminRoute(route) {
		writeJSON(w, 404, errBody{OK: false, Error: "未知接口: " + route})
		return
	}
	// 方法收口：写路由必须 POST（只读除外），杜绝 GET 绕过 CSRF。
	// 只读性来自 adminHandlers 的 ro 标记，不再查独立的 adminReadOnlyRoutes
	// ——与用户端同构：少一张表就少一处漂移。
	if !requireWriteMethodRO(w, r, entry.ro) {
		return
	}
	if !checkCSRF(r, sess) {
		apiErr(w, "CSRF 校验失败，请刷新页面重试", 403)
		return
	}

	entry.h(s, w, r, route, sess)
}

// verifyAdminCredential 校验管理员账号密码。
//
// 返回值语义（三者必须严格区分，混用会掩盖故障）：
//   - ok=true            → 认证通过
//   - ok=false, err=nil  → 账号不存在 / 已停用 / 密码不匹配（真正的 401）
//   - err!=nil           → 数据库不可用等基础设施故障（500，且不计失败次数）
//
// 关联：adminLogin（调用方）、password.Verify（哈希校验，自动识别 Argon2id/bcrypt）。
func (s *Server) verifyAdminCredential(r *http.Request, username, pass string) (map[string]any, bool, error) {
	row, qerr := s.App.DB.QueryRow(
		"SELECT id, username, pass_hash FROM admins WHERE username = ? AND enabled = 1 LIMIT 1", username)
	if qerr == mydb.ErrNoRows {
		return nil, false, nil // 账号不存在或已停用，属正常认证失败
	}
	if qerr != nil {
		logErr("admin_login", r, "查询管理员账号失败（数据库不可用）", qerr)
		return nil, false, qerr
	}
	verified, verr := VerifyPassword(strOf(row, "pass_hash"), pass)
	if verr != nil {
		// 哈希串损坏/算法不认识：不泄露细节，按认证失败处理，但留日志便于运维发现脏数据
		logErr("admin_login", r, "管理员密码哈希无法解析", verr)
		return row, false, nil
	}
	return row, verified, nil
}
