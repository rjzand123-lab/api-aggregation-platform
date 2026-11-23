// 管理端 · 密钥字段兼容策略
//
// 为什么单独成文件：admincore.go 已有 1700+ 行（远超本项目 200 行约定），
// 继续往里加会让它更难维护。新增功能一律拆到独立文件，按职责命名。
//
// 语义说明见 internal/app/field_compat.go：
// 上游不支持某字段（典型是思考控制）时，网关按密钥上配置的策略处理，
// 而不是悄悄替用户决定——静默舍弃会让客户端拿到与预期相反的结果。
package httpsrv

import (
	"encoding/json"
	"strings"

	"net/http"
)

func (s *Server) adminKeyCompatSet(w http.ResponseWriter, r *http.Request) {
	// 设置密钥的字段兼容策略（管理端）
	//
	// 与 userapi 的同名接口逻辑一致，区别是管理端可以改任意密钥
	// （不需要 user_id 归属校验）。
	body, err := decodeJSONBody(r)
	if err != nil {
		apiErr(w, "请求体必须是合法的 JSON", 400)
		return
	}
	keyID := appInt(body, "id")
	if keyID <= 0 {
		apiErr(w, "参数错误：缺少密钥 ID", 400)
		return
	}
	mode := strings.ToLower(strings.TrimSpace(strOf(body, "mode")))
	if !validCompatMode(mode) {
		apiErr(w, "mode 取值必须是 passthrough / convert_only / ensure", 400)
		return
	}
	fields := map[string]string{}
	if raw, ok := body["fields"].(map[string]any); ok {
		for k, v := range raw {
			sv, _ := v.(string)
			sv = strings.ToLower(strings.TrimSpace(sv))
			if sv == "" {
				continue
			}
			if !validCompatMode(sv) {
				apiErr(w, "字段 "+k+" 的策略取值必须是 passthrough / convert_only / ensure", 400)
				return
			}
			fields[strings.ToLower(strings.TrimSpace(k))] = sv
		}
	}
	raw, _ := json.Marshal(map[string]any{"mode": mode, "fields": fields})
	affected, _, err := s.App.DB.Exec("UPDATE client_keys SET compat_json = ? WHERE id = ?", string(raw), keyID)
	if err != nil {
		apiErr(w, "更新失败", 500)
		return
	}
	if affected == 0 {
		apiErr(w, "密钥不存在", 404)
		return
	}
	s.App.CacheClear("keys")
	apiOK(w, map[string]any{"mode": mode, "fields": fields})
}
