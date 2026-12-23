// 支付宝公开模型/厂商目录（只读，不依赖源或 API Key）：供正常源表单「支付宝设置」拉取厂商复选框。
package httpsrv

import (
	"net/http"
)

// alipayCatalog 返回支付宝公开目录的模型与厂商清单。
func (s *Server) alipayCatalog(w http.ResponseWriter, r *http.Request, route string, sess *session) {
	res := s.App.ProbeAlipayCatalog()
	if !res.OK {
		apiErr(w, "支付宝模型目录拉取失败："+res.Message, 400)
		return
	}
	apiOK(w, map[string]any{
		"models": res.Models,
		"items":  res.Items,
		"url":    res.URL,
	})
}
