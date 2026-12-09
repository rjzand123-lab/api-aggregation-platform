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

// adminRelayProbeExtra relay_probe 与 Trae 上传解析（管理端入口）
func (s *Server) adminRelayProbeExtra(w http.ResponseWriter, r *http.Request, route string, sess *session) {
	switch route {
	case "relay_probe":
		s.relayProbeRun(w, r, 0)
	default:
		s.adminTraeExtra(w, r, route)
	}
}

// relayProbeRun relay_probe 本体，双端共用（ownerUID 语义同 relayAccountDispatch）
//
// ## 为什么必须带 ownerUID（2026-12-09 用户端校验审查 #44）
//
// 探测结果原本无条件写进 SettingPut("relay_probe_"+id)——那是**全局设置**，
// 管理端后台的渠道列表读它做「上次探测于 …」展示。用户端也能调这条路由，
// 于是任何一个登录用户都能反复改写后台显示的探测状态（写入面越权），
// 还能借本站的出口对固定渠道域名做出站请求。
//
// 现在：ownerUID > 0（用户端）只返回本次探测结果、**不落库**；
// ownerUID == 0（管理端）才写缓存，保持后台原有行为。
func (s *Server) relayProbeRun(w http.ResponseWriter, r *http.Request, ownerUID int) {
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
	// 只有管理端才落全局设置：用户端探测只是「帮我看一眼通不通」，
	// 不该改写后台的渠道探测状态。
	if ownerUID == 0 {
		// 缓存 300s 供列表页复用
		cache := map[string]any{
			"state": res.State, "http": res.HTTP, "ms": res.MS,
			"checked_at": res.CheckedAt, "via": res.Via,
		}
		if b, err := json.Marshal(cache); err == nil {
			s.App.SettingPut("relay_probe_"+id, string(b))
		}
	}
	apiOK(w, map[string]any{
		"id": id, "state": res.State, "http": res.HTTP,
		"ms": res.MS, "checked_at": res.CheckedAt, "via": res.Via,
	})
}

// publicSources 公开源清单（首页/价格页用，只含启用且非用户自有源）
//
// 2026-12-07 审查修复：这里原先未登录就把渠道的 name（上游厂商/中转名）、
// models、vision_models 全发出去，等于公开上游供应链——谁家中转、用了哪些
// 模型、按档位怎么分组，全都能推断。
//
// 现在的对外口径只有「站点有几条可用渠道、各属哪个档位」，够首页/价格页
// 展示数量，不足以还原上游结构（name/models/vision_models 一律不再出库）。
func (s *Server) publicSources(w http.ResponseWriter, r *http.Request) {
	rows, err := s.App.DB.Query(
		`SELECT id, tier FROM api_sources
		 WHERE status = 1 AND user_id IS NULL ORDER BY priority ASC, id ASC`)
	if err != nil {
		// 固定文案：驱动原文（库名/列名/账号）只进日志，不进匿名响应
		logErr("public_sources", r, "查询公开源清单失败", err)
		writeJSON(w, 500, map[string]any{"error": "查询失败"})
		return
	}
	out := make([]map[string]any, 0, len(rows))
	for _, r := range rows {
		out = append(out, map[string]any{
			"id":   appInt(r, "id"),
			"tier": appInt(r, "tier"),
		})
	}
	apiOK(w, map[string]any{"sources": out})
}
