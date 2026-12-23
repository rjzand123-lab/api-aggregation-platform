// Trae 扫码登录的 HTTP 层：发起/轮询/浏览器回调。
// 从 adminrelay.go 拆出；纯工具函数在 admin-trae-login-util.go。
// Trae 需服务端保存握手中间态（PKCE verifier + ECDSA 私钥），故有 start/poll 往返。
// 安全：start/poll 走管理端鉴权+CSRF；callback 为浏览器跳转，由一次性 state 保证安全；
// 任何响应都不回显 token/refreshToken/私钥。

package httpsrv

import (
	"net/http"
	"net/url"
	"strings"

	"aiapigo/internal/app"
)

// adminTraeLoginStart trae_login_start：发起扫码登录，返回授权链接
//
// body.region 可选：cn（默认）/ ai（国际版）/ enterprise（企业版）。
// 缺省按 CN，保持既有前端不改也能用。
func (s *Server) adminTraeLoginStart(w http.ResponseWriter, r *http.Request) {
	s.adminTraeLoginStartForOwner(w, r, 0)
}

// adminTraeLoginStartForOwner 按调用方分档：用户端（ownerUID>0）登录发起
// 失败只给脱敏文案，管理员保留完整诊断。
func (s *Server) adminTraeLoginStartForOwner(w http.ResponseWriter, r *http.Request, ownerUID int) {
	var body map[string]any
	if msg := decodeBodyInto(r, &body); msg != "" {
		apiErr(w, msg, 400)
		return
	}
	sid := appInt(body, "source_id")
	regionRaw, _ := body["region"].(string)
	region := app.TraeLoginRegionOf(regionRaw)
	// 不接受任何请求头推导出的「本站地址」：回调地址固定 127.0.0.1（见
	// app.traeLoginCallbackURL），授权链接里没有任何取自请求头的目标地址。
	data, errMsg := s.App.TraeLoginStart(sid, region)
	if errMsg != "" {
		msg := "发起 Trae 登录失败：" + errMsg
		if ownerUID > 0 {
			msg = "发起 Trae 登录失败，请稍后重试"
		}
		apiErr(w, msg, 400)
		return
	}
	apiOK(w, data)
}

// adminTraeLoginComplete trae_login_complete：粘贴回调地址完成登录。
// 与 adminTraeLoginBridge 不同（无会话、给本机中转脚本）：本接口走正常
// 管理端鉴权+CSRF，是管理员在后台主动粘贴的写操作。
// Trae 只接受 127.0.0.1 回调，浏览器地址栏里的 authCodeInfo 粘回来即可完成。
func (s *Server) adminTraeLoginComplete(w http.ResponseWriter, r *http.Request) {
	s.adminTraeLoginCompleteForOwner(w, r, 0)
}

// adminTraeLoginCompleteForOwner 按角色分档：用户端失败只回脱敏文案。
func (s *Server) adminTraeLoginCompleteForOwner(w http.ResponseWriter, r *http.Request, ownerUID int) {
	var body map[string]any
	if msg := decodeBodyInto(r, &body); msg != "" {
		apiErr(w, msg, 400)
		return
	}
	raw := strings.TrimSpace(strOf(body, "url"))
	if raw == "" {
		apiErr(w, "请粘贴浏览器地址栏里的完整回调地址", 400)
		return
	}
	ok, msg := s.App.TraeLoginCallbackFromURL(raw)
	if !ok {
		if ownerUID > 0 {
			msg = "完成登录失败，请重新发起或粘贴完整回调地址"
		}
		apiErr(w, msg, 400)
		return
	}
	apiOK(w, map[string]any{"message": msg})
}

// adminTraeLoginPoll trae_login_poll：轮询扫码结果
//
// ready 时回传凭据 JSON 串（与手动上传解析出的形状一致），
// 由前端填进凭据框、再由现有保存流程加密落库。
func (s *Server) adminTraeLoginPoll(w http.ResponseWriter, r *http.Request) {
	s.adminTraeLoginPollForOwner(w, r, 0)
}

// adminTraeLoginPollForOwner 轮询登录结果，用户端 only 脱敏失败原因。
func (s *Server) adminTraeLoginPollForOwner(w http.ResponseWriter, r *http.Request, ownerUID int) {
	var body map[string]any
	if msg := decodeBodyInto(r, &body); msg != "" {
		apiErr(w, msg, 400)
		return
	}
	state := strings.TrimSpace(strOf(body, "state"))
	if state == "" {
		apiErr(w, "缺少 state", 400)
		return
	}
	res := s.App.TraeLoginPoll(state)
	switch strOf(res, "status") {
	case "ready":
		apiOK(w, map[string]any{
			"status":     "ready",
			"credential": strOf(res, "credential"),
			"userId":     strOf(res, "userId"),
			"username":   strOf(res, "username"),
		})
	case "failed":
		errMsg := strOf(res, "error")
		if ownerUID > 0 {
			errMsg = "登录失败，请重新发起"
		}
		apiOK(w, map[string]any{
			"status": "failed",
			"error":  errMsg,
		})
	default:
		apiOK(w, map[string]any{"status": "waiting"})
	}
}

// adminTraeLoginCallback 浏览器扫码后的回调页。
// 浏览器直接打开，故返回 HTML 而非 JSON。
// 原始查询串整体交给 App 层解析：授权码藏在 authCodeInfo 的 JSON 串里，
// 需先 decodeURIComponent 一次再解析；细节集中在 TraeLoginCallback。
func (s *Server) adminTraeLoginCallback(w http.ResponseWriter, r *http.Request) {
	rawQuery := r.URL.RawQuery
	// 少数网关会把整串再包一层，这里解一次便于 App 层统一处理
	if d, err := url.QueryUnescape(rawQuery); err == nil && d != "" && strings.Contains(d, "=") {
		rawQuery = d
	}
	ok, msg := s.App.TraeLoginCallback(rawQuery)
	writeHTML(w, traeLoginCallbackHTML(ok, msg))
}
