// 管理端模型别名绑定路由：model_bindings_list/save/delete、accounts_bindings_list、
// abilities_rebuild（显式重建 abilities 索引，供管理员按需调用）。
package httpsrv

import (
	"net/http"
	"strings"

	"aiapigo/internal/app"
)

// adminModelBindings 绑定相关路由分发。
func (s *Server) adminModelBindings(w http.ResponseWriter, r *http.Request, route string, _ *session) {
	switch route {
	case "model_bindings_list":
		s.adminModelBindingsList(w, r)
	case "model_bindings_save":
		s.adminModelBindingsSave(w, r)
	case "model_bindings_delete":
		s.adminModelBindingsDelete(w, r)
	case "accounts_bindings_list":
		s.adminAccountsBindingsList(w, r)
	case "abilities_rebuild":
		s.adminAbilitiesRebuild(w, r)
	default:
		apiErr(w, "未知接口", 404)
	}
}

// adminModelBindingsList 绑定列表（可按公共模型/渠道/供应商/状态过滤）。
func (s *Server) adminModelBindingsList(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	filter := app.BindingFilter{
		PublicModel: strings.TrimSpace(q.Get("public_model")),
		ChannelID:   app.AtoiSafe(q.Get("channel_id")),
		ProviderID:  app.AtoiSafe(q.Get("provider_id")),
		Limit:       app.AtoiSafe(q.Get("limit")),
		Offset:      app.AtoiSafe(q.Get("offset")),
	}
	if sv := strings.TrimSpace(q.Get("status")); sv != "" && sv != "all" {
		st := app.AtoiSafe(sv)
		if st != 0 && st != 1 {
			apiErr(w, "status 只能是 0 或 1", 400)
			return
		}
		filter.Status = &st
	}
	list := s.App.ListBindings(filter)
	if list == nil {
		list = []app.ModelBinding{}
	}
	apiOK(w, map[string]any{"bindings": list, "total": len(list)})
}

// adminModelBindingsSave 新增/更新别名绑定（套 §4.2.5 约束；错误文案来自 app 层）。
func (s *Server) adminModelBindingsSave(w http.ResponseWriter, r *http.Request) {
	body, err := decodeJSONBody(r)
	if err != nil {
		apiErr(w, "请求体必须是合法的 JSON", 400)
		return
	}
	in := app.BindingInput{
		ID:              int64(appInt(body, "id")),
		PublicModel:     strOf(body, "public_model"),
		ProviderID:      intPtrFromBody(body, "provider_id"),
		ChannelID:       intPtrFromBody(body, "channel_id"),
		UpstreamModel:   strOf(body, "upstream_model"),
		UpstreamModelID: intPtrFromBody(body, "upstream_model_id"),
		Priority:        appInt(body, "priority"),
		MigratedFrom:    strOf(body, "migrated_from"),
	}
	status := 1
	if v, ok := body["status"]; ok && v != nil {
		if p := statusPtrOf(v); p != nil {
			status = *p
		}
	} else if in.ID > 0 {
		// 更新时未提交 status：保留库中原状态，避免编辑优先级把停用绑定意外启用。
		if old, ok := s.App.BindingByID(in.ID); ok {
			status = old.Status
		}
	}
	in.Status = status
	id, msg := s.App.SaveBinding(in)
	if msg != "" {
		apiErr(w, msg, 400)
		return
	}
	apiOK(w, map[string]any{"id": id})
}

// adminModelBindingsDelete 删除绑定。
func (s *Server) adminModelBindingsDelete(w http.ResponseWriter, r *http.Request) {
	body, _ := decodeJSONBody(r)
	id := int64(appInt(body, "id"))
	if msg := s.App.DeleteBinding(id); msg != "" {
		apiErr(w, msg, 400)
		return
	}
	apiOK(w, map[string]any{"id": id})
}

// adminAccountsBindingsList 账号 → 模型授权视图（只读；输出不含明文 key）。
func (s *Server) adminAccountsBindingsList(w http.ResponseWriter, r *http.Request) {
	channelID := app.AtoiSafe(r.URL.Query().Get("channel_id"))
	accounts, err := s.App.AccountBindings(channelID)
	if err != nil {
		apiErr(w, "查询账号授权失败", 500)
		return
	}
	if accounts == nil {
		accounts = []app.AccountBindingsView{}
	}
	apiOK(w, map[string]any{"accounts": accounts, "total": len(accounts)})
}

// adminAbilitiesRebuild 显式重建 abilities 索引（保存源时不自动跑，避免写放大）。
func (s *Server) adminAbilitiesRebuild(w http.ResponseWriter, _ *http.Request) {
	n, err := s.App.RebuildAbilitiesFromBindings()
	if err != nil {
		apiErr(w, "重建模型绑定索引失败", 500)
		return
	}
	apiOK(w, map[string]any{"count": n})
}
