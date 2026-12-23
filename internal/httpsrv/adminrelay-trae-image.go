// Trae 文生图路由（付费操作）：显式点击才执行，按张扣上游积分。
package httpsrv

import (
	"net/http"
	"strings"
)

// adminRelayTraeDrawImage trae_draw_image 路由：读取 prompt/size 与凭据后调用生图。
// ownerUID 由用户端入口传入，经 relayCredentialForBody 做源归属校验。
func (s *Server) adminRelayTraeDrawImage(w http.ResponseWriter, r *http.Request, ownerUID ...int) {
	body, err := decodeJSONBody(r)
	if err != nil {
		apiErr(w, "请求体必须是合法的 JSON", 400)
		return
	}
	plain, keyID, msg := s.relayCredentialForBody(body, uidOf(ownerUID))
	if msg != "" {
		apiErr(w, msg, 400)
		return
	}
	cred := s.App.TraeResolveCredential(plain, keyID)
	if cred == nil {
		apiErr(w, "Trae 凭据不完整：需要 token / gateway / appId", 400)
		return
	}
	prompt := strings.TrimSpace(strOf(body, "prompt"))
	size := strings.TrimSpace(strOf(body, "size"))
	if prompt == "" {
		apiErr(w, "请填写生图描述", 400)
		return
	}
	res := s.App.TraeDrawImage(cred, prompt, size)
	if !res.OK {
		apiErr(w, relayProbeUserMsg(ownerUID, res.Error), 400)
		return
	}
	out := map[string]any{
		"uri": res.URI, "prompt": res.Prompt, "size": res.Size,
	}
	if res.Data != "" {
		out["image"] = res.Data
	}
	if res.Error != "" {
		out["warning"] = res.Error
	}
	if uidOf(ownerUID) > 0 && !res.OK {
		out["warning"] = "生成失败，请稍后重试"
	}
	apiOK(w, out)
}
