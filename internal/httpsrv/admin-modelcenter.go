// 管理端模型注册中心路由：能力定义/版本/上游模型/快照/价格版本的列表与保存。
package httpsrv

import (
	"encoding/json"
	"net/http"
	"strings"

	"aiapigo/internal/app"
)

// adminModelCenter 模型中心路由分发。
func (s *Server) adminModelCenter(w http.ResponseWriter, r *http.Request, route string, _ *session) {
	switch route {
	case "model_definitions_list":
		s.adminModelDefinitionsList(w, r)
	case "model_definitions_save":
		s.adminModelDefinitionsSave(w, r)
	case "model_versions_list":
		s.adminModelVersionsList(w, r)
	case "model_versions_save":
		s.adminModelVersionsSave(w, r)
	case "upstream_models_list":
		s.adminUpstreamModelsList(w, r)
	case "upstream_models_save":
		s.adminUpstreamModelsSave(w, r)
	case "model_capability_snapshots_list":
		s.adminModelSnapshotsList(w, r)
	case "model_price_versions_list":
		s.adminModelPriceVersionsList(w, r)
	case "model_price_versions_save":
		s.adminModelPriceVersionsSave(w, r)
	default:
		apiErr(w, "未知接口", 404)
	}
}

// jsonTextOf 任意 JSON 值（字符串/对象/数组）→ 文本；nil 返回空串。
func jsonTextOf(v any) string {
	switch x := v.(type) {
	case nil:
		return ""
	case string:
		return strings.TrimSpace(x)
	default:
		b, err := json.Marshal(x)
		if err != nil {
			return ""
		}
		return string(b)
	}
}

// nullableStrPtrFromBody 读取可选字符串字段：缺失/null/空串 → nil。
func nullableStrPtrFromBody(body map[string]any, key string) *string {
	v, ok := body[key]
	if !ok || v == nil {
		return nil
	}
	s, _ := v.(string)
	s = strings.TrimSpace(s)
	if s == "" {
		return nil
	}
	return &s
}

// intPtrFromBody 读取可选整型字段：缺失/null/0 → nil，负数保留给校验拒绝。
func intPtrFromBody(body map[string]any, key string) *int {
	v, ok := body[key]
	if !ok || v == nil {
		return nil
	}
	n := intOfAny(map[string]any{"v": v}, "v")
	if n == 0 {
		return nil
	}
	return &n
}

func (s *Server) adminModelDefinitionsList(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	list, err := s.App.ListModelDefinitions(q.Get("scope"), q.Get("model_key"))
	if err != nil {
		apiErr(w, "查询能力定义失败", 500)
		return
	}
	apiOK(w, map[string]any{"definitions": list, "total": len(list)})
}

func (s *Server) adminModelDefinitionsSave(w http.ResponseWriter, r *http.Request) {
	body, err := decodeJSONBody(r)
	if err != nil {
		apiErr(w, "请求体必须是合法的 JSON", 400)
		return
	}
	in := app.ModelDefinitionInput{
		ID:           appInt(body, "id"),
		ModelKey:     strOf(body, "model_key"),
		Scope:        strOf(body, "scope"),
		Capabilities: jsonTextOf(body["capabilities"]),
		Params:       jsonTextOf(body["params"]),
		Source:       strOf(body, "source"),
	}
	id, msg := s.App.SaveModelDefinition(in)
	if msg != "" {
		apiErr(w, msg, 400)
		return
	}
	apiOK(w, map[string]any{"id": id})
}

func (s *Server) adminModelVersionsList(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	list, err := s.App.ListModelVersions(q.Get("scope"), q.Get("model_key"))
	if err != nil {
		apiErr(w, "查询模型版本失败", 500)
		return
	}
	apiOK(w, map[string]any{"versions": list, "total": len(list)})
}

func (s *Server) adminModelVersionsSave(w http.ResponseWriter, r *http.Request) {
	body, err := decodeJSONBody(r)
	if err != nil {
		apiErr(w, "请求体必须是合法的 JSON", 400)
		return
	}
	in := app.ModelVersionInput{
		ID:                appInt(body, "id"),
		ModelKey:          strOf(body, "model_key"),
		Scope:             strOf(body, "scope"),
		Version:           strOf(body, "version"),
		Status:            statusPtrOf(body["status"]),
		CapabilitiesDefID: intPtrFromBody(body, "capabilities_def_id"),
		EffectiveFrom:     nullableStrPtrFromBody(body, "effective_from"),
		EffectiveTo:       nullableStrPtrFromBody(body, "effective_to"),
	}
	id, msg := s.App.SaveModelVersion(in)
	if msg != "" {
		apiErr(w, msg, 400)
		return
	}
	apiOK(w, map[string]any{"id": id})
}

func (s *Server) adminUpstreamModelsList(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	list, err := s.App.ListUpstreamModels(app.AtoiSafe(q.Get("provider_id")), app.AtoiSafe(q.Get("channel_id")))
	if err != nil {
		apiErr(w, "查询上游模型失败", 500)
		return
	}
	apiOK(w, map[string]any{"upstream_models": list, "total": len(list)})
}

func (s *Server) adminUpstreamModelsSave(w http.ResponseWriter, r *http.Request) {
	body, err := decodeJSONBody(r)
	if err != nil {
		apiErr(w, "请求体必须是合法的 JSON", 400)
		return
	}
	in := app.UpstreamModelInput{
		ID:           appInt(body, "id"),
		ProviderID:   appInt(body, "provider_id"),
		UpstreamName: strOf(body, "upstream_name"),
		ChannelID:    intPtrFromBody(body, "channel_id"),
		DisplayName:  strOf(body, "display_name"),
		Status:       statusPtrOf(body["status"]),
	}
	id, msg := s.App.SaveUpstreamModel(in)
	if msg != "" {
		apiErr(w, msg, 400)
		return
	}
	apiOK(w, map[string]any{"id": id})
}

func (s *Server) adminModelSnapshotsList(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	list, err := s.App.ListCapabilitySnapshots(app.AtoiSafe(q.Get("channel_id")), q.Get("upstream_model"), app.AtoiSafe(q.Get("limit")))
	if err != nil {
		apiErr(w, "查询能力快照失败", 500)
		return
	}
	apiOK(w, map[string]any{"snapshots": list, "total": len(list)})
}

func (s *Server) adminModelPriceVersionsList(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	list, err := s.App.ListModelPriceVersions(q.Get("scope"), q.Get("model_key"))
	if err != nil {
		apiErr(w, "查询价格版本失败", 500)
		return
	}
	apiOK(w, map[string]any{"price_versions": list, "total": len(list)})
}

func (s *Server) adminModelPriceVersionsSave(w http.ResponseWriter, r *http.Request) {
	body, err := decodeJSONBody(r)
	if err != nil {
		apiErr(w, "请求体必须是合法的 JSON", 400)
		return
	}
	in := app.ModelPriceVersionInput{
		ID:            appInt(body, "id"),
		ModelKey:      strOf(body, "model_key"),
		Scope:         strOf(body, "scope"),
		PriceRuleID:   appInt(body, "price_rule_id"),
		Version:       strOf(body, "version"),
		EffectiveFrom: strOf(body, "effective_from"),
		EffectiveTo:   nullableStrPtrFromBody(body, "effective_to"),
	}
	id, msg := s.App.SaveModelPriceVersion(in)
	if msg != "" {
		apiErr(w, msg, 400)
		return
	}
	apiOK(w, map[string]any{"id": id})
}
