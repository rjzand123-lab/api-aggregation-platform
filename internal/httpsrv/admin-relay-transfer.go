// 反代账号导入/导出路由（2026-12-23）：管理端与用户端共用，按源归属校验。
package httpsrv

import (
	"net/http"
	"strings"

	"aiapigo/internal/app"
)

// adminRelayTransfer relay_account_export / relay_account_import
// ownerUID：0=管理端（可操作全局源）；>0=用户端（仅自己的源）。
func (s *Server) adminRelayTransfer(w http.ResponseWriter, r *http.Request, body map[string]any, ownerUID int, route string) {
	sid := appInt(body, "source_id")
	owner, ok := s.relaySourceFor(sid, ownerUID)
	if !ok {
		msg, code := relayErrNotFound()
		apiErr(w, msg, code)
		return
	}
	if route == "relay_account_export" {
		s.relayAccountExport(w, r, sid, owner.Protocol)
		return
	}
	s.relayAccountImport(w, r, body, sid, owner.Protocol)
}

// relayAccountExport 导出该源的全部账号（凭据明文，请当密码保管）
func (s *Server) relayAccountExport(w http.ResponseWriter, r *http.Request, sid int, protocol string) {
	rows := s.App.SourceKeysAll(sid)
	out := make([]map[string]any, 0, len(rows))
	for _, k := range rows {
		plain := s.App.KeyDecrypt(strOf(k, "key_value"))
		rec, ok := app.RelayTransferExport(protocol, plain)
		if !ok {
			continue
		}
		rec["note"] = strOf(k, "note")
		out = append(out, rec)
	}
	apiOK(w, map[string]any{"accounts": out, "total": len(out)})
}

// relayAccountImport 导入账号文件（先预览后确认：preview=1 只回脱敏清单）
func (s *Server) relayAccountImport(w http.ResponseWriter, r *http.Request, body map[string]any, sid int, protocol string) {
	raw := strings.TrimSpace(strOf(body, "content"))
	if raw == "" {
		apiErr(w, "请提供要导入的账号文件内容（content）", 400)
		return
	}
	preview, msg := app.RelayTransferPreview(raw)
	if msg != "" {
		apiErr(w, msg, 400)
		return
	}
	if app.BoolToIntVal(body["preview"]) == 1 {
		apiOK(w, map[string]any{"accounts": preview, "total": len(preview)})
		return
	}
	creds, uids, skipped, emsg := app.RelayTransferParseImport(raw)
	if emsg != "" {
		apiErr(w, emsg, 400)
		return
	}
	existing := map[string]bool{}
	for _, k := range s.App.SourceKeysAll(sid) {
		plain := s.App.KeyDecrypt(strOf(k, "key_value"))
		if uid := app.RelayTransferUIDOf(protocol, plain); uid != "" {
			existing[uid] = true
		}
	}
	keys := make([]app.SourceKeyInput, 0, len(creds))
	imported, overwritten := 0, 0
	for i, cred := range creds {
		uid := uids[i]
		if existing[uid] {
			overwritten++
		} else {
			imported++
		}
		keys = append(keys, app.SourceKeyInput{Note: uid, Value: cred, Enabled: 1})
	}
	if len(keys) == 0 {
		apiOK(w, map[string]any{"imported": 0, "skipped": skipped, "message": "没有可导入的账号"})
		return
	}
	// 追加到现有账号之后：先读出已有账号，再合并提交（去重按 uid 覆盖由 saveSourceKeys 落库）
	base := make([]app.SourceKeyInput, 0)
	for _, k := range s.App.SourceKeysAll(sid) {
		plain := s.App.KeyDecrypt(strOf(k, "key_value"))
		if plain == "" {
			continue
		}
		uid := app.RelayTransferUIDOf(protocol, plain)
		if uid != "" && containsUID(uids, uid) {
			continue // 同 uid 覆盖：旧记录丢弃，用导入的替换
		}
		base = append(base, app.SourceKeyInput{ID: intOfAny(k, "id"), Note: strOf(k, "note"), Value: plain, Enabled: app.BoolToIntVal(k["enabled"]), Shared: app.BoolToIntVal(k["shared"]), SharedSet: true})
	}
	if err := s.App.SaveSourceKeys(sid, append(base, keys...)); err != nil {
		serverErr(w, r, "relay_account_import", "保存导入账号失败", err)
		return
	}
	apiOK(w, map[string]any{"imported": imported, "overwritten": overwritten, "skipped": skipped,
		"message": "导入完成"})
}

// containsUID 判断 uid 是否在列表里
func containsUID(list []string, uid string) bool {
	for _, v := range list {
		if v == uid {
			return true
		}
	}
	return false
}
