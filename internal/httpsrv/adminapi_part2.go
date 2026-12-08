// 本文件由 adminapi.go 按职责拆分而来，当前 108 行，未触及 200 行目标线，
// 不需要豁免声明。
//
// 历史注记：这里曾写着「豁免声明：当前 212 行」。2026-12-07 审查复核，
// 文件当时实际只有 107 行（HEAD 版本就是 107 行），声明与实现不符，
// 属于「先写后豁免 / 行数不实」，已按实际行数撤销。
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

	// 构建身份写进响应头（2026-12-08）：让「未知接口」这类报错能自己说明
	// 「我是哪一版」。放头不放 body——body 必须与「自用模式隐藏路由」那条
	// 404 字节级一致，否则探测者能靠差异判断接口是否原本存在。
	buildHeaders(w.Header())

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
	if !ok || !s.adminAlive(r, sess) {
		apiErr(w, "未登录或没有后台权限", 401)
		return
	}
	// 自用模式：纯付费运营相关的管理端接口一律 404（2026-11-23）
	//
	// 放在鉴权之后：管理端未登录本来就 401，这里只管「已登录但功能已下线」。
	// 与用户端同口径用 404，避免暴露「原本有财务/卡密模块」。
	// 直接写 404 而不是走 apiErr：要求与「未知接口」那条 404 字节级一致。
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
