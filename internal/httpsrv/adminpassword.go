// 管理员「修改自己的密码」（route=admin_pass_change，2026-12-07 审查修复）。
//
// 为什么必须补这条通道：全仓此前没有任何管理员改密/重置接口，安装时生成的
// 初始密码只能一直用（且旧实现把它明文打进启动日志）。这里提供「校验旧密码 +
// 设置新密码」的自助入口：
//   - 必须是已登录的管理员会话（route 未登记 pub，走 handleAdminAPI 的鉴权 + CSRF）；
//   - 校验当前密码（Argon2id/bcrypt 自动识别），再校验新密码强度（复用注册基线：
//     8-72 字符、同时含字母与数字）；
//   - 成功后写一条管理员操作审计（本项目无独立管理员操作表，落应用日志）；
//   - 成功后用 sessionStore.delByUID 踢掉该管理员**其它**会话，保留当前会话，
//     让「改密即使旧 Cookie 失效」真正生效（adminAlive 只校验账号是否启用，
//     无法表达这层语义）；并尽力删除安装期的一次性初始密码文件。
package httpsrv

import (
	"log"
	"net/http"
	"os"
	"path/filepath"

	"aiapigo/internal/app"
	"aiapigo/internal/mydb"
)

// adminPassChange 修改当前登录管理员自己的密码（编排：校验 → 落库 → 审计 → 踢旧会话）。
func (s *Server) adminPassChange(w http.ResponseWriter, r *http.Request, _ string, sess *session) {
	body, err := decodeJSONBody(r)
	if err != nil {
		apiErr(w, "请求体必须是合法的 JSON", 400)
		return
	}
	oldPass := strOf(body, "old_password")
	newPass := strOf(body, "new_password")
	if msg := validatePassChangeInput(oldPass, newPass); msg != "" {
		apiErr(w, msg, 400)
		return
	}
	if code, msg := s.checkOldAdminPassword(r, sess.UID, oldPass); code != 0 {
		apiErr(w, msg, code)
		return
	}
	if !s.saveAdminPassword(w, r, sess.UID, newPass) {
		return
	}
	log.Printf("admin_audit action=pass_change admin_id=%d username=%s ip=%s result=ok",
		sess.UID, sess.Name, clientIP(r))
	revoked := s.sess.delByUID(sess.UID, "admin", sessionID(r, "admin"))
	removeInitialPasswordFile(s.App.Cfg.Root)
	apiOK(w, map[string]any{"revoked_sessions": revoked})
}

// validatePassChangeInput 校验新旧密码的静态规则，返回空串表示通过。
func validatePassChangeInput(oldPass, newPass string) string {
	if oldPass == "" || newPass == "" {
		return "请填写当前密码与新密码"
	}
	if newPass == oldPass {
		return "新密码不能与当前密码相同"
	}
	// 强度下限：复用注册/建号同一套基线（长度 + 字符类别），避免两处规则漂移。
	return app.RegisterValidatePassword(newPass)
}

// checkOldAdminPassword 校验当前密码。code==0 表示通过；否则给出（HTTP 状态码, 文案）。
//
// 数据库故障与「密码错」严格区分：故障回 500 且不泄露细节，密码错回 400。
func (s *Server) checkOldAdminPassword(r *http.Request, uid int, oldPass string) (int, string) {
	row, qerr := s.App.DB.QueryRow(
		"SELECT pass_hash FROM admins WHERE id = ? AND enabled = 1 LIMIT 1", uid)
	if qerr == mydb.ErrNoRows {
		return 401, "账号不存在或已停用"
	}
	if qerr != nil {
		logErr("admin_pass_change", r, "读取管理员密码哈希失败（数据库不可用）", qerr)
		return 500, "服务暂时不可用，请稍后重试"
	}
	ok, verr := VerifyPassword(strOf(row, "pass_hash"), oldPass)
	if verr != nil {
		logErr("admin_pass_change", r, "管理员密码哈希无法解析", verr)
		return 500, "服务暂时不可用，请稍后重试"
	}
	if !ok {
		return 400, "当前密码不正确"
	}
	return 0, ""
}

// saveAdminPassword 计算新哈希并落库；失败时自行写响应并返回 false。
func (s *Server) saveAdminPassword(w http.ResponseWriter, r *http.Request, uid int, newPass string) bool {
	hash, herr := HashPassword(newPass)
	if herr != nil {
		apiErr(w, "密码哈希失败", 500)
		return false
	}
	affected, _, uerr := s.App.DB.Exec(
		"UPDATE admins SET pass_hash = ? WHERE id = ? AND enabled = 1", hash, uid)
	if uerr != nil {
		logErr("admin_pass_change", r, "更新管理员密码失败", uerr)
		apiErr(w, "更新失败", 500)
		return false
	}
	if affected == 0 {
		apiErr(w, "账号不存在或已停用", 400)
		return false
	}
	return true
}

// removeInitialPasswordFile 删除安装期写入的一次性初始密码文件（0600）。
//
// 路径与 install.WriteInitialPasswordFile 保持一致（install/.admin_initial_password）。
// 这里只做 best-effort：文件可能不存在（Web 向导安装 / 已删过），删失败也只记日志。
func removeInitialPasswordFile(root string) {
	if root == "" {
		return
	}
	p := filepath.Join(root, "install", ".admin_initial_password")
	if err := os.Remove(p); err != nil && !os.IsNotExist(err) {
		log.Printf("admin_pass_change: 删除初始密码文件失败 %s: %v", p, err)
	}
}
