// 用户端登录凭据校验（从 userapi.go 拆出）。
//
// 与路由表、分发入口分开放：凭据校验是安全敏感点（哈希算法、失败语义、
// 限速配合），审阅时应独立看；而 userapi.go 是纯粹的 route 分发。
package httpsrv

import (
	"net/http"

	"aiapigo/internal/mydb"
)

// verifyUserCredential 校验用户账号密码。
//
// 返回值语义与 verifyAdminCredential 一致（管理端/用户端各留一份，避免跨文件耦合）：
//   - ok=true            → 认证通过
//   - ok=false, err=nil  → 账号不存在 / 已停用 / 密码不匹配（真正的 401）
//   - err!=nil           → 数据库不可用等基础设施故障（500，且不计失败次数）
//
// 关联：userapi_part2.go 的 login 分支、password.Verify（Argon2id/bcrypt 自动识别）。
func (s *Server) verifyUserCredential(r *http.Request, username, pass string) (map[string]any, bool, error) {
	row, qerr := s.App.DB.QueryRow(
		"SELECT id, username, pass_hash, level, enabled, status, ban_reason FROM users WHERE username = ? LIMIT 1", username)
	if qerr == mydb.ErrNoRows {
		return nil, false, nil
	}
	if qerr != nil {
		logErr("user_login", r, "查询用户账号失败（数据库不可用）", qerr)
		return nil, false, qerr
	}
	if appInt(row, "enabled") != 1 || appInt(row, "status") == 2 || appInt(row, "status") == 0 {
		return row, false, nil // 已停用/封禁按认证失败处理，不暴露「账号存在但被禁用」
	}
	verified, verr := VerifyPassword(strOf(row, "pass_hash"), pass)
	if verr != nil {
		logErr("user_login", r, "用户密码哈希无法解析", verr)
		return row, false, nil
	}
	return row, verified, nil
}