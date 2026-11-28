// 豆包渠道的专属管理员路由：doubao_creds_check / doubao_probe。
//
// 与其他反代渠道的差异：
//   · 凭据是**裸 Cookie 头**，不是 JSON（JSON 只是可选增强形态）；
//   · 校验**不联网**——必需 cookie 齐不齐是本地就能判定的事实，
//     打一次上游只会把「cookie 过期」和「cookie 缺失」混成同一个 401；
//   · 模型清单来自网页菜单的 model_item_key，上游没有稳定 /models，
//     这里返回**静态候选**并明确标注，不假装是从上游拉的。
//
// 安全：全部 POST + 管理员会话 + CSRF；返回体只给 cookie 项名与前 4 位，
// 绝不回显完整会话。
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

// adminRelayProvidersDoubaoProbe doubao_probe 路由分支
//
// 返回豆包网页菜单里的模型候选（model_item_key）。这些 key 是**上游的**
// 真实标识，不是我们编的名字；但清单本身是静态的——菜单会随账号套餐变化，
// 管理员可照网页菜单增删。
func (s *Server) adminRelayProvidersDoubaoProbe(w http.ResponseWriter, r *http.Request, ownerUID ...int) {
	plain, _, msg := s.relayCredentialWithKey(r, ownerUID...)
	if msg != "" {
		apiErr(w, msg, 400)
		return
	}
	if cred := app.DoubaoParseCredential(plain); cred == nil {
		apiOK(w, map[string]any{
			"ok":    false,
			"error": app.DoubaoCredentialError(plain),
		})
		return
	}
	apiOK(w, map[string]any{
		"ok":      true,
		"models":  app.DoubaoCatalogModels(),
		"source":  "static",
		"message": "豆包上游没有稳定的模型目录接口，以上是网页菜单的 model_item_key 候选",
	})
}
