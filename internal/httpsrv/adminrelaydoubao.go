// 豆包渠道的专属管理员路由：doubao_creds_check / doubao_probe。
// 凭据是裸 Cookie 头；校验不联网（缺项本地可判，联网只会把「过期」和「缺失」混成一个 401）；
// 模型清单由 doubao_probe 真拉上游菜单，拉不到才回落静态候选。
// 安全：全部 POST + 管理员会话 + CSRF；返回体只给 cookie 项名与前 4 位。
package httpsrv

import (
	"aiapigo/internal/app"
	"net/http"
)

// adminRelayProvidersDoubaoCredsCheck doubao_creds_check 路由分支
//
// 只做「凭据能不能解析成该协议需要的字段」这一件事，不发网络请求。
// 真正能不能用要等首次转发才知道（cookie 可能已过期，那只能由上游回答）。
func (s *Server) adminRelayProvidersDoubaoCredsCheck(w http.ResponseWriter, r *http.Request, ownerUID ...int) {
	plain, _, msg := s.relayCredentialWithKey(r, ownerUID...)
	if msg != "" {
		apiErr(w, msg, 400)
		return
	}
	cred := app.DoubaoParseCredential(plain)
	if cred == nil {
		apiOK(w, map[string]any{
			"ok":    false,
			"error": app.DoubaoCredentialError(plain),
		})
		return
	}
	apiOK(w, map[string]any{
		"ok":      true,
		"masked":  app.DoubaoMaskCookie(cred.Cookie),
		"error":   "",
		"message": "凭据完整：四项必需 cookie 齐全。保存后首次转发会真实验证会话是否有效",
	})
}

// adminRelayProvidersDoubaoProbe doubao_probe 路由分支：拿 Cookie 真拉上游菜单。
// 拉不到时回落静态候选并明确标注来源，不假装是从上游拿的。
func (s *Server) adminRelayProvidersDoubaoProbe(w http.ResponseWriter, r *http.Request, ownerUID ...int) {
	plain, _, msg := s.relayCredentialWithKey(r, ownerUID...)
	if msg != "" {
		apiErr(w, msg, 400)
		return
	}
	cred := app.DoubaoParseCredential(plain)
	if cred == nil {
		apiOK(w, map[string]any{
			"ok":    false,
			"error": app.DoubaoCredentialError(plain),
		})
		return
	}
	// 真拉上游菜单；失败时回落静态表并明确标注，不假装是从上游拿的
	items, srcURL, err := s.App.DoubaoFetchCatalog(cred)
	if err == nil && len(items) > 0 {
		apiOK(w, map[string]any{
			"ok":      true,
			"models":  items,
			"source":  "upstream",
			"url":     srcURL,
			"message": "已从豆包上游菜单拉取 " + app.Itoa(len(items)) + " 个模型",
		})
		return
	}
	fallback := "静态候选（上游拉取失败：" + err.Error() + "）"
	apiOK(w, map[string]any{
		"ok":      true,
		"models":  app.DoubaoCatalogModels(),
		"source":  "static",
		"message": fallback,
	})
}
