// 用户端模型中心只读视图：仅返回本人 user_id 名下渠道的绑定与可用模型。
package httpsrv

import (
	"net/http"
	"sort"
	"strings"

	"aiapigo/internal/app"
)

// userModelBindingsList 用户端只读路由：本人名下渠道的模型绑定 + 去重后的可用公共模型。
// 不提供任何写操作，不暴露其他用户或全局范围（channel_id IS NULL）的绑定。
func (s *Server) userModelBindingsList(w http.ResponseWriter, _ *http.Request, _ string, _ *session, user map[string]any) {
	uid := appInt(user, "id")
	bindings, err := s.App.UserModelBindings(uid)
	if err != nil {
		apiErr(w, "查询模型绑定失败", 500)
		return
	}
	if bindings == nil {
		bindings = []app.UserModelBinding{}
	}
	seen := map[string]bool{}
	models := make([]string, 0)
	for _, b := range bindings {
		if b.Status != 1 {
			continue
		}
		pub := strings.TrimSpace(b.PublicModel)
		if pub == "" {
			continue
		}
		k := strings.ToLower(pub)
		if seen[k] {
			continue
		}
		seen[k] = true
		models = append(models, pub)
	}
	// 稳定输出，避免每次请求顺序不同导致前端闪烁。
	sort.Strings(models)
	apiOK(w, map[string]any{"bindings": bindings, "models": models, "total": len(bindings)})
}
