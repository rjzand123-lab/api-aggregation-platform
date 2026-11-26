// 本文件由 adminrelay.go 按职责拆分而来（原文件超 200 行硬上限）。
package httpsrv

import (
	"net/http"
	"strings"
)

// relayCredentialWithKey 同 relayCredential，但额外返回 source_keys.id
//
// gemini-cli / qwen-code / qoder 等需要续期的渠道要把新 token 回写到对应密钥行，
// 只有 keyID 存在时才能写；内联凭据（尚未保存）keyID 为 0。
func (s *Server) relayCredentialWithKey(r *http.Request, ownerUID ...int) (plain string, keyID int, errMsg string) {
	body, err := decodeJSONBody(r)
	if err != nil {
		return "", 0, "请求体必须是合法的 JSON"
	}
	if c := strings.TrimSpace(strOf(body, "credential")); c != "" {
		return c, 0, ""
	}
	sid := appInt(body, "source_id")
	if sid <= 0 {
		return "", 0, "缺少凭据：请提供 credential（凭据 JSON）或 source_id（已保存的源）"
	}
	// 归属校验（越权关卡）：传 source_id 时本函数会**解密该源的上游凭据**，
	// 若不校验，用户端传别人的 source_id 就能拿到别人的账号凭据。
	// ownerUID 缺省 0 = 管理端（保持既有调用点行为不变）。
	if _, ok := s.relaySourceFor(sid, uidOf(ownerUID)); !ok {
		msg, _ := relayErrNotFound()
		return "", 0, msg
	}
	row, err := s.App.DB.QueryRow(
		"SELECT id, key_value FROM source_keys WHERE source_id = ? AND enabled = 1 ORDER BY id ASC LIMIT 1", sid)
	if err != nil || row == nil {
		return "", 0, "该源没有可用的上游凭据"
	}
	p := s.App.KeyDecrypt(strOf(row, "key_value"))
	if p == "" {
		return "", 0, "凭据解密失败（.keys/enc.key 不可用或数据损坏）"
	}
	return p, intOfAny(row, "id"), ""
}

// relayCredential 解析请求里的凭据
//
// 两种来源（与 PHP wb_cred_from_request 一致）：
//   - source_id：已保存的源 → 查库解密（编辑既有源的场景）
//   - credential：内联凭据 JSON（新增源、尚未保存的场景）
//
// 两者都没有时明确报错，不猜。
func (s *Server) relayCredential(r *http.Request, ownerUID ...int) (cred map[string]any, plain string, errMsg string) {
	body, err := decodeJSONBody(r)
	if err != nil {
		return nil, "", "请求体必须是合法的 JSON"
	}
	// 内联凭据优先（新增源场景）
	if c := strings.TrimSpace(strOf(body, "credential")); c != "" {
		return nil, c, ""
	}
	// 已保存源：取第一个密钥解密
	sid := appInt(body, "source_id")
	if sid <= 0 {
		return nil, "", "缺少凭据：请提供 credential（凭据 JSON）或 source_id（已保存的源）"
	}
	// 归属校验：同 relayCredentialWithKey，防止用户端读到别人的上游凭据
	if _, ok := s.relaySourceFor(sid, uidOf(ownerUID)); !ok {
		msg, _ := relayErrNotFound()
		return nil, "", msg
	}
	row, err := s.App.DB.QueryRow(
		"SELECT key_value FROM source_keys WHERE source_id = ? AND enabled = 1 ORDER BY id ASC LIMIT 1", sid)
	if err != nil || row == nil {
		return nil, "", "该源没有可用的上游凭据"
	}
	p := s.App.KeyDecrypt(strOf(row, "key_value"))
	if p == "" {
		return nil, "", "凭据解密失败（.keys/enc.key 不可用或数据损坏）"
	}
	return nil, p, ""
}

// uidOf 取可变 ownerUID 的第一个值（缺省 0 = 管理端）
//
// 为什么用可变参数而不是直接加必填参数：这两个凭据函数有 11 个调用点，
// 其中绝大多数是管理端（行为必须完全不变）。可变参数让管理端调用点一行都不用改，
// 只有用户端入口显式传 uid——改动面最小，也最难漏改（漏传 = 保持管理端语义，
// 而不是静默变成「谁都能读」）。
func uidOf(ownerUID []int) int {
	if len(ownerUID) > 0 {
		return ownerUID[0]
	}
	return 0
}
