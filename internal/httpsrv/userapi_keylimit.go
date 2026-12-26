// 用户端「密钥偏好」设置：每分钟上限 + 超长处置。
//
// 从 userapi_part5.go 拆出（该文件已 187 行，再加分支会超 200 目标线）。
// 只处理**用户自己能决定**的偏好项；权限类（档位/类型）不在此处。
package httpsrv

import "net/http"

// userKeysKeyLimitUpdate 用户修改自己密钥的每分钟上限与超长处置
//
// 安全要点：必须校验密钥归属（WHERE id = ? AND user_id = ?），
// 否则改 id 就能改别人的密钥。这是与后台接口的唯一实质差别。
func (s *Server) userKeysKeyLimitUpdate(w http.ResponseWriter, r *http.Request, user map[string]any) {
	uid := appInt(user, "id")
	body, _ := decodeJSONBody(r)
	keyID := appInt(body, "id")
	if keyID <= 0 {
		apiErr(w, "参数错误", 400)
		return
	}
	row, err := s.App.DB.QueryRow(
		"SELECT rpm_limit, trim_accept, dsh_session_accept, auto_gen_session_id FROM client_keys WHERE id = ? AND user_id = ?", keyID, uid)
	if err != nil || row == nil {
		apiErr(w, "密钥不存在", 400)
		return
	}
	// 不传保持原值，支持只改其中一项
	rpm := appInt(row, "rpm_limit")
	if _, ok := body["rpm_limit"]; ok {
		rpm = keyRPMLimit(body)
	}
	trim := appInt(row, "trim_accept")
	if _, ok := body["trim_accept"]; ok {
		trim = keyTrimAccept(body)
	}
	// dsh 会话头缺失时是否接受随机分配：-1 跟随全局 / 0 拒绝 / 1 接受
	dshAccept := appInt(row, "dsh_session_accept")
	if _, ok := body["dsh_session_accept"]; ok {
		dshAccept = keyDSHSessionAccept(body)
	}
	// 客户端未传会话 ID 时是否由平台生成：0 关（默认） / 1 开
	autoGen := appInt(row, "auto_gen_session_id")
	if _, ok := body["auto_gen_session_id"]; ok {
		autoGen = keyAutoGenSessionID(body)
	}
	// 用户自设的上限**不允许超过等级默认值**（防止用户给自己无限放宽）。
	// 放宽只能由管理员在后台做——后台接口 adminKeyLimitUpdate 不设此限。
	if max := s.App.RPMLevelDefault(appInt(user, "level")); max > 0 {
		if rpm <= 0 || rpm > max {
			rpm = 0 // 归 0 = 跟随等级默认值，等价于「用满该等级的上限」
		}
	}
	s.App.DB.Exec("UPDATE client_keys SET rpm_limit = ?, trim_accept = ?, dsh_session_accept = ?, auto_gen_session_id = ? WHERE id = ? AND user_id = ?",
		rpm, trim, dshAccept, autoGen, keyID, uid)
	s.App.CacheClear("keys")
	apiOK(w, map[string]any{"rpm_limit": rpm, "trim_accept": trim, "dsh_session_accept": dshAccept, "auto_gen_session_id": autoGen})
}
