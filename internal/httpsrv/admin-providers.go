// 管理端供应商 CRUD 路由：providers_list / provider_save / provider_delete。
package httpsrv

import (
	"net/http"

	"aiapigo/internal/app"
)

// adminProviders 供应商路由分发。
func (s *Server) adminProviders(w http.ResponseWriter, r *http.Request, route string, _ *session) {
	switch route {
	case "providers_list":
		s.adminProvidersList(w, r)
	case "provider_save":
		s.adminProviderSave(w, r)
	case "provider_delete":
		s.adminProviderDelete(w, r)
	default:
		apiErr(w, "未知接口", 404)
	}
}

// adminProvidersList 供应商列表（启用优先、id 升序）。
func (s *Server) adminProvidersList(w http.ResponseWriter, _ *http.Request) {
	list, err := s.App.ListProviders()
	if err != nil {
		apiErr(w, "查询供应商失败", 500)
		return
	}
	apiOK(w, map[string]any{"providers": list})
}

// statusPtrOf 解析可选 status 字段：布尔或 0/1 数字；缺失/null 返回 nil。
func statusPtrOf(v any) *int {
	if v == nil {
		return nil
	}
	var st int
	if b, ok := v.(bool); ok {
		if b {
			st = 1
		}
	} else {
		st = intOfAny(map[string]any{"v": v}, "v")
	}
	return &st
}

// parseProviderInput 请求体 → app.ProviderInput（纯解析）。
func parseProviderInput(body map[string]any) app.ProviderInput {
	in := app.ProviderInput{
		ID:      appInt(body, "id"),
		Code:    strOf(body, "code"),
		Name:    strOf(body, "name"),
		Kind:    strOf(body, "kind"),
		Website: strOf(body, "website"),
		Remark:  strOf(body, "remark"),
	}
	if v, ok := body["status"]; ok {
		in.Status = statusPtrOf(v)
	}
	return in
}

// adminProviderSave 新增/更新供应商（code 唯一、name 必填；status=0 即停用）。
func (s *Server) adminProviderSave(w http.ResponseWriter, r *http.Request) {
	body, err := decodeJSONBody(r)
	if err != nil {
		apiErr(w, "请求体必须是合法的 JSON", 400)
		return
	}
	id, msg := s.App.SaveProvider(parseProviderInput(body))
	if msg != "" {
		apiErr(w, msg, 400)
		return
	}
	apiOK(w, map[string]any{"id": id})
}

// adminProviderDelete 删除供应商：其下无渠道才物理删除，有渠道拒绝并提示停用。
func (s *Server) adminProviderDelete(w http.ResponseWriter, r *http.Request) {
	body, _ := decodeJSONBody(r)
	id := appInt(body, "id")
	if msg := s.App.DeleteProvider(id); msg != "" {
		apiErr(w, msg, 400)
		return
	}
	apiOK(w, map[string]any{"id": id})
}
