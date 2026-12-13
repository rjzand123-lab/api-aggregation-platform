// 用户注册（2026-12-13）：免邀请码，支持邀请链接。
//
// 契约与登录同一套：匿名小体积请求体、IP 限速、Argon2id 哈希、
// 成功后直接建会话并下发 Cookie，前端无需再跳一次登录。
//
// ## 邀请口径
//
// 注册表单**没有邀请码输入框**：来源由邀请链接的 ?invite= 参数带进来。
// 邀请码无效/被禁用/不存在一律**静默当作自然注册**——不能因为邀请码填错
// 就让用户注册不了，那会把「链接过期」变成「注册失败」。
package httpsrv

import (
	"net/http"
	"strings"

	"aiapigo/internal/app"
)

// userRegister 处理 route=register
func (s *Server) userRegister(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		apiErr(w, "仅支持 POST", 405)
		return
	}
	// 注册是匿名入口，用与登录同一个限速桶：同 IP 连刷会先被锁
	ip := clientIP(r)
	if s.throttleLocked("user", ip) {
		apiErr(w, "尝试过于频繁，请 15 分钟后再试", 429)
		return
	}
	body, ok := decodeAnonymousBody(w, r)
	if !ok {
		return
	}
	username := strings.TrimSpace(strOf(body, "username"))
	password := strOf(body, "password")
	password2 := strOf(body, "password2")
	inviteCode := strings.TrimSpace(strOf(body, "invite"))

	// 用户名规则与前端一致（3-50 位，字母数字下划线短横线中文）。
	// 前端只是体验，服务端才是裁决：绕过 JS 直接打接口也必须拦住。
	if msg := registerUsernameInvalidMsg(username); msg != "" {
		apiErr(w, msg, 400)
		return
	}
	if msg := app.RegisterValidatePassword(password); msg != "" {
		apiErr(w, msg, 400)
		return
	}
	if password2 != "" && password != password2 {
		apiErr(w, "两次输入的密码不一致", 400)
		return
	}

	// 先查重再插入只是为了让用户拿到「用户名已存在」这句人话；
	// 真正的唯一性由 uk_username 兜底（并发下查重必然漏）。
	if row, _ := s.App.DB.QueryRow("SELECT id FROM users WHERE username = ?", username); row != nil {
		apiErr(w, "用户名已存在", 400)
		return
	}
	hash, herr := HashPassword(password)
	if herr != nil {
		apiErr(w, "密码处理失败，请稍后重试", 500)
		return
	}
	// 邀请人解析：无效码回 0（自然注册），不报错
	inviterID := s.App.InviterIDByCode(inviteCode)

	// inviter_id 用 NULL 表达「没有邀请人」：写 0 会让按邀请人统计时
	// 把所有自然注册都算到 id=0 名下（那一行根本不存在）。
	var inviterArg any
	if inviterID > 0 {
		inviterArg = inviterID
	}
	_, lastID, err := s.App.DB.Exec(
		"INSERT INTO users (username, pass_hash, level, enabled, inviter_id) VALUES (?,?,?,1,?)",
		username, hash, 0, inviterArg)
	if err != nil {
		// 唯一索引冲突（并发同名注册）也走这里：回同一句话，不泄露底层报错
		if isDupKeyError(err) {
			apiErr(w, "用户名已存在", 400)
			return
		}
		apiErr(w, "注册失败，请稍后重试", 500)
		return
	}
	newID := int(lastID)
	// 赠包在注册成功之后发：发包失败不能让注册失败（用户已经建好了）。
	// 幂等由 invite_grants 的唯一索引兜住，这里不重试也不补偿。
	if inviterID > 0 {
		s.App.GrantInviteSignupBonus(inviterID, newID)
	}

	// 注册即登录：与 login 同一套会话与 Cookie 处理
	_, sessID := s.sess.create(newID, username, "user")
	setSessionCookie(w, r, "user", sessID)
	s.throttleClear("user", ip)
	apiOK(w, map[string]any{"user": map[string]any{
		"id": newID, "username": username, "level": 0,
	}})
}

// isDupKeyError 判断唯一键冲突（MySQL 1062）
//
// 并发同名注册时先查重会漏，真正的拦截在这里：把它翻译成「用户名已存在」
// 而不是 500，否则用户看到的是「注册失败」却不知道为什么。
func isDupKeyError(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "error 1062") || strings.Contains(msg, "duplicate entry")
}

// registerUsernameInvalidMsg 注册用户名规则；合法返回空串
//
// 与前端正则逐字一致（3-50 位，字母/数字/下划线/短横线/中文）。
// 按 rune 计数：中文用户名按字节算会被误判超长。
func registerUsernameInvalidMsg(name string) string {
	n := len([]rune(name))
	if n < 3 || n > 50 {
		return "用户名长度须为 3-50 个字符"
	}
	for _, c := range name {
		if c == '_' || c == '-' ||
			(c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') ||
			(c >= '0' && c <= '9') ||
			(c >= 0x4e00 && c <= 0x9fa5) {
			continue
		}
		return "用户名只能包含字母、数字、下划线、短横线或中文"
	}
	return ""
}
