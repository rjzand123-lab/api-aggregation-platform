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
func (s *Server) relayCredentialWithKey(r *http.Request) (plain string, keyID int, errMsg string) {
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
func (s *Server) relayCredential(r *http.Request) (cred map[string]any, plain string, errMsg string) {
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
