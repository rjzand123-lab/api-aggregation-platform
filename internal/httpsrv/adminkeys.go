// 管理端密钥路由：按 route 分发到各分支实现。
// 详细决策记录已移入知识库与提交说明。
package httpsrv

import (
	"net/http"
	"strings"
)

// adminKeys 密钥管理
func (s *Server) adminKeys(w http.ResponseWriter, r *http.Request, route string, sess *session) {
	switch route {
	case "keys":
		s.adminKeysList(w, r)
	case "key_create":
		s.adminKeysCreate(w, r)
	case "key_toggle", "key_ds_toggle", "key_rep_toggle", "key_prefer_toggle":
		s.adminKeysToggle(w, r, route)
	case "key_delete":
		s.adminKeysDelete(w, r)
	case "key_type_update":
		s.adminKeysTypeUpdate(w, r)
	case "key_limit_update":
		s.adminKeyLimitUpdate(w, r)
	case "key_batch":
		s.adminKeyBatch(w, r)
	// 阶段 7 T7.4：密钥访问控制（IP 白/黑名单、模型/源权限、并发/TPM）
	case "key_access_get":
		s.adminKeyAccessGet(w, r)
	case "key_access_update":
		s.adminKeyAccessUpdate(w, r)
	}
}

// ---- 合并自 adminkeys_part2.go ----

// 管理端密钥的「偏好类」更新与批量操作。
//
// 从 adminkeys.go 拆出（加完每分钟上限/超长处置后原文件 273 行，超 240 死线）。
// 拆分依据是**职责**：这里只处理「用户可自选的偏好」与「批量开关」，
// 权限类变更（key_tiers / key_type / tier_locked）留在 adminkeys.go。

// adminKeyLimitUpdate 改密钥的每分钟上限与超长处置
//
// 与 key_type_update（权限）分开的理由：这两项是**偏好**不是权限，
// 用户自己也能改，管理员代改时不该走权限接口（那会连带重算档位）。
func (s *Server) adminKeyLimitUpdate(w http.ResponseWriter, r *http.Request) {
	body, _ := decodeJSONBody(r)
	keyID := appInt(body, "id")
	if keyID <= 0 {
		apiErr(w, "参数错误", 400)
		return
	}
	row, err := s.App.DB.QueryRow("SELECT rpm_limit, trim_accept, auto_gen_session_id FROM client_keys WHERE id = ?", keyID)
	if err != nil || row == nil {
		apiErr(w, "密钥不存在", 400)
		return
	}
	// 不传保持原值：本路由也承担「只改其中一项」的请求
	rpm := appInt(row, "rpm_limit")
	if _, ok := body["rpm_limit"]; ok {
		rpm = keyRPMLimit(body)
	}
	trim := appInt(row, "trim_accept")
	if _, ok := body["trim_accept"]; ok {
		trim = keyTrimAccept(body)
	}
	// 客户端未传会话 ID 时是否由平台生成：0 关（默认） / 1 开
	autoGen := appInt(row, "auto_gen_session_id")
	if _, ok := body["auto_gen_session_id"]; ok {
		autoGen = keyAutoGenSessionID(body)
	}
	s.App.DB.Exec("UPDATE client_keys SET rpm_limit = ?, trim_accept = ?, auto_gen_session_id = ? WHERE id = ?", rpm, trim, autoGen, keyID)
	s.App.CacheClear("keys")
	apiOK(w, map[string]any{"rpm_limit": rpm, "trim_accept": trim, "auto_gen_session_id": autoGen})
}

// adminKeyBatch 批量删除/启用/停用密钥
func (s *Server) adminKeyBatch(w http.ResponseWriter, r *http.Request) {
	body, _ := decodeJSONBody(r)
	action := strOf(body, "action")
	ids := toIntList(body["ids"])
	if len(ids) == 0 {
		apiErr(w, "请选择密钥", 400)
		return
	}
	// 与 user_batch 同一上限（200）：没有上限时一条请求可以删光全库密钥，
	// 且 IN 占位符会随 ids 长度无限膨胀。
	if len(ids) > 200 {
		apiErr(w, "一次最多操作 200 个密钥", 400)
		return
	}
	// 数组全参数化 IN 占位符，杜绝注入
	placeholders := strings.TrimSuffix(strings.Repeat("?,", len(ids)), ",")
	args := make([]any, 0, len(ids))
	for _, id := range ids {
		args = append(args, id)
	}
	var affected int64
	var err error
	switch action {
	case "delete":
		affected, _, err = s.App.DB.Exec("DELETE FROM client_keys WHERE id IN ("+placeholders+")", args...)
	case "disable":
		affected, _, err = s.App.DB.Exec("UPDATE client_keys SET enabled = 0 WHERE id IN ("+placeholders+")", args...)
	case "enable":
		affected, _, err = s.App.DB.Exec("UPDATE client_keys SET enabled = 1 WHERE id IN ("+placeholders+")", args...)
	default:
		apiErr(w, "action 必须是 delete/disable/enable", 400)
		return
	}
	if err != nil {
		apiErr(w, "批量操作失败", 500)
		return
	}
	s.App.CacheClear("keys")
	apiOK(w, map[string]any{"affected": affected})
}
