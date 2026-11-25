// 本文件由 adminextra.go 按职责拆分而来（原文件超 200 行硬上限）。
package httpsrv

import (
	"aiapigo/internal/app"
	"encoding/base64"
	"encoding/json"
	"net/http"
)

// adminTraeExtra Trae 上传解析相关路由
func (s *Server) adminTraeExtra(w http.ResponseWriter, r *http.Request, route string) {
	switch route {
	case "trae_cred_parse":
		data, _, errMsg := readUploadOrRaw(r, maxCredUpload)
		if errMsg != "" {
			apiErr(w, errMsg, 400)
			return
		}
		res := app.TraeVaultParse(string(data))
		if !res.OK {
			apiErr(w, res.Error, 400)
			return
		}
		// 凭据 JSON 原样返回给前端保存（不回显 token 片段）
		credJSON, _ := json.Marshal(res.Credential)
		msg := "Trae 凭据已解析，请保存"
		if res.Expired {
			msg = "Trae 凭据已解析，请保存（⚠ token 已过期，需重新登录后重新上传）"
		}
		apiOK(w, map[string]any{
			"credential":  string(credJSON),
			"source":      res.Source,
			"userId":      res.UserID,
			"username":    res.Username,
			"expiredAt":   res.ExpiredAt,
			"expired":     res.Expired,
			"hasDeviceId": res.DeviceID != "",
			"message":     msg,
		})

	case "trae_models_import":
		data, fname, errMsg := readUploadOrRaw(r, maxModelsUpload)
		if errMsg != "" {
			apiErr(w, errMsg, 400)
			return
		}
		// 自动识别：SQLite（state.vscdb）或 models.json
		var models []map[string]any
		var product string
		source := "models.json"
		if app.TraeIsSQLite(data) {
			j, perr := app.TraeVscdbModelMap(data)
			if perr != nil {
				apiErr(w, "这个 state.vscdb 里没有找到模型目录：请确认是 Trae CN 的 User/globalStorage/state.vscdb，且该账号在 IDE 里登录过", 400)
				return
			}
			parsed := app.TraeParseModelMap(j, []string{"solo_agent", "chat_v3", "builder_v3"})
			if !parsed.OK {
				apiErr(w, parsed.Error, 400)
				return
			}
			models, product = parsed.Models, parsed.Product
			source = "state.vscdb"
		} else {
			parsed := app.TraeParseModelsSnapshot(string(data))
			if !parsed.OK {
				apiErr(w, parsed.Error, 400)
				return
			}
			models, product = parsed.Models, parsed.Product
		}
		effortCount := 0
		for _, m := range models {
			if v, ok := m["reasoning"]; ok && v != nil {
				effortCount++
			}
		}
		apiOK(w, map[string]any{
			"count":        len(models),
			"models":       models,
			"product":      product,
			"effortModels": effortCount,
			"source":       source,
			"file":         fname,
		})
	}
}

var _ = base64.StdEncoding

// adminRelayProbeExtra relay_probe 与 Trae 上传解析
func (s *Server) adminRelayProbeExtra(w http.ResponseWriter, r *http.Request, route string, sess *session) {
	switch route {
	case "relay_probe":
		body, err := decodeJSONBody(r)
		if err != nil {
			apiErr(w, "请求体必须是合法的 JSON", 400)
			return
		}
		id := strOf(body, "id")
		if id == "" {
			apiErr(w, "缺少渠道 id", 400)
			return
		}
		// 查该渠道的 default_url
		var defaultURL string
		for _, p := range relayProtocols {
			if p.ID == id {
				defaultURL = p.DefaultURL
				break
			}
		}
		if defaultURL == "" {
			apiErr(w, "未知渠道", 400)
			return
		}
		res := s.App.RelayProbeHost(defaultURL)
		// 缓存 300s 供列表页复用
		cache := map[string]any{
			"state": res.State, "http": res.HTTP, "ms": res.MS,
			"checked_at": res.CheckedAt, "via": res.Via,
		}
		if b, err := json.Marshal(cache); err == nil {
			s.App.SettingPut("relay_probe_"+id, string(b))
		}
		apiOK(w, map[string]any{
			"id": id, "state": res.State, "http": res.HTTP,
			"ms": res.MS, "checked_at": res.CheckedAt, "via": res.Via,
		})
	default:
		s.adminTraeExtra(w, r, route)
	}
}

// publicSources 公开源清单（首页用，只含启用且非用户自有源）
func (s *Server) publicSources(w http.ResponseWriter) {
	rows, err := s.App.DB.Query(
		`SELECT id, name, tier, models, vision_models, status FROM api_sources
		 WHERE status = 1 AND user_id IS NULL ORDER BY priority ASC, id ASC`)
	if err != nil {
		writeJSON(w, 500, map[string]any{"error": "查询失败"})
		return
	}
	out := make([]map[string]any, 0, len(rows))
	for _, r := range rows {
		out = append(out, map[string]any{
			"id":            appInt(r, "id"),
			"name":          strOf(r, "name"),
			"tier":          appInt(r, "tier"),
			"models":        app.JSONStrings(strOf(r, "models")),
			"vision_models": app.JSONStrings(strOf(r, "vision_models")),
			"status":        appInt(r, "status"),
		})
	}
	apiOK(w, map[string]any{"sources": out})
}
