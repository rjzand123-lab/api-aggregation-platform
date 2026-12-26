// 管理端 API（/api/admin?route=...）。
// 详细决策记录已移入知识库与提交说明。
package httpsrv

import (
	"aiapigo/internal/app"
	"aiapigo/internal/mydb"
	"net/http"
	"strings"
)

// ---- 合并自 adminapi_part2.go ----

// 本文件由 adminapi.go 按职责拆分而来，当前 108 行，未触及 200 行目标线，
// 详细决策记录已移入知识库与提交说明。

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
		s.auditAdminWrite(w, r, entry, route, nil)
		return
	}

	sess, _, ok := s.currentSession(r, "admin")
	if !ok || !s.adminAlive(r, sess) {
		apiErr(w, "未登录或没有后台权限", 401)
		return
	}
	// 阶段 7 RBAC：角色权限点判定（无权限 403，不泄露路由所需权限点）。
	// 位置在会话+adminAlive 之后、自用模式隐藏之前：403 只对已登录管理员出现，
	// 未知路由仍在上面回 404 形状；放在方法收口与 CSRF 之前，越权请求连写方法
	// 校验都不用等。空权限点（既没显式标注也推不出）按拒绝处理，见 adminperm.go。
	if !s.requireAdminPerm(w, sess, entry, route) {
		s.auditDenied(r, sess, entry, route)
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
		s.auditDenied(r, sess, entry, route)
		return
	}
	if !checkCSRF(r, sess) {
		s.auditDenied(r, sess, entry, route)
		apiErr(w, "CSRF 校验失败，请刷新页面重试", 403)
		return
	}

	// 阶段 7 T7.12：写路由执行后落一条管理操作审计（adminauditlogs 另一张表）。
	// 读路由（ro）不记；拒绝路径在更早的 return 里，不属于「执行了一次操作」。
	s.auditAdminWrite(w, r, entry, route, sess)
}

// verifyAdminCredential 校验管理员账号密码。
// 详细决策记录已移入知识库与提交说明。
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

// ---- 合并自 adminapi_part3.go ----

// 本文件由 adminapi.go 按职责拆分而来（原文件超 200 行硬上限）。

// adminLogin 管理员登录（admins 表为唯一认证来源，密码 Argon2id）。
func (s *Server) adminLogin(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		apiErr(w, "仅支持 POST", 405)
		return
	}
	// 匿名入口用固定小上限（64KB）：超限回 413，不把驱动/IO 原文回给前端
	body, ok := decodeAnonymousBody(w, r)
	if !ok {
		return
	}
	username := strings.TrimSpace(strOf(body, "username"))
	pass := strOf(body, "password")
	ip := clientIP(r)
	if !s.adminLoginGate(w, r, ip, username) {
		return
	}
	row, okAuth, authErr := s.verifyAdminCredential(r, username, pass)
	if authErr != nil {
		// 数据库故障必须与「密码错」区分开，且不计失败次数——数据库挂掉会把
		// 所有管理员锁死在限速里。
		s.recordLoginAttempt(r, "admin", 0, username, false, "db_error")
		apiErr(w, "服务暂时不可用，请稍后重试", 500)
		return
	}
	if !okAuth {
		s.adminLoginFail(ip, username)
		s.recordLoginAttempt(r, "admin", 0, username, false, "bad_cred")
		apiErr(w, "用户名或密码错误", 401)
		return
	}
	s.adminLoginClear(ip, username)
	s.recordLoginAttempt(r, "admin", appInt(row, "id"), username, true, "")
	s.issueAdminSession(w, r, row, pass)
}

// adminLoginGate 登录前置校验：CSRF 与二维限速。通过返回 true，否则已写好响应返回 false。
// login 是 pub 路由，必须在 handler 内显式校验 CSRF；缺 token/会话直接 403。
func (s *Server) adminLoginGate(w http.ResponseWriter, r *http.Request, ip, username string) bool {
	loginSess, _, hasSess := s.currentSession(r, "admin")
	if !hasSess || !checkCSRF(r, loginSess) {
		apiErr(w, "CSRF 校验失败，请刷新页面重试", 403)
		return false
	}
	// 二维限速：IP 与账号任一维度超限即拒（见 adminloginguard.go）。
	if s.adminLoginLocked(ip, username) {
		s.recordLoginAttempt(r, "admin", 0, username, false, "locked")
		apiErr(w, "尝试过于频繁，请 15 分钟后再试", 429)
		return false
	}
	return true
}

// issueAdminSession 登录成功后签发管理端会话：旧 bcrypt 懒迁移为 Argon2id、
// 建会话、写 Cookie、清掉登录前的匿名会话、回写身份。
func (s *Server) issueAdminSession(w http.ResponseWriter, r *http.Request, row map[string]any, pass string) {
	// 懒迁移：旧 bcrypt 登录成功后升级为 Argon2id（已是最新算法时内部直接跳过）
	s.UpgradePasswordIfNeeded("admins", appInt(row, "id"), pass, strOf(row, "pass_hash"))
	_, id := s.sess.create(appInt(row, "id"), strOf(row, "username"), "admin")
	if id == "" {
		apiErr(w, "会话服务暂不可用", 503)
		return
	}
	setSessionCookie(w, r, "admin", id)
	// 登录成功后清掉登录前那条匿名（UID=0）/旧会话：adminAlive 已拒绝 UID<=0 的
	// 会话，但它会一直占内存到 24h GC，主动清理更干净。
	if oldID := sessionID(r, "admin"); oldID != "" && oldID != id {
		s.sess.del(oldID)
	}
	apiOK(w, map[string]any{"admin": map[string]any{
		"id": appInt(row, "id"), "username": strOf(row, "username"),
	}})
}
