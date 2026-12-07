// Trae 扫码登录的 HTTP 层：发起 / 轮询 / 浏览器回调。
//
// 从 adminrelay.go 拆出独立文件（原文件已接近 200 行上限，且这组路由
// 与「渠道增删改」职责不同）。本文件原本 257 行，又按「HTTP 处理 vs
// 纯工具函数」拆出 admin-trae-login-util.go（HTML 输出、URL 推导、
// 内网判定），函数体逐字搬迁未改一个字节。
//
// 与 WorkBuddy 的差别：Trae 需要服务端保存握手中间态（PKCE verifier +
// ECDSA 私钥），所以有 start/poll 两次往返，而不是纯无状态。
//
// 安全：
//   - start / poll 走正常管理端鉴权 + CSRF（管理员在后台点击触发）
//   - callback 是浏览器跳转，无法带会话与 CSRF，单独在 adminapi 入口前置
//     拦截；安全性由一次性随机 state 保证（见 TraeLoginCallback 注释）
//   - 任何响应都不回显 token / refreshToken / 私钥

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
		apiErr(w, "发起 Trae 登录失败："+errMsg, 400)
		return
	}
	apiOK(w, data)
}

// adminTraeLoginComplete trae_login_complete：粘贴回调地址完成登录
//
// 与 adminTraeLoginBridge 的区别：那个是给本机中转脚本用的（无会话，
// 前置鉴权之外）；这个走**正常管理端鉴权 + CSRF**——是管理员在后台里
// 主动粘贴，属于已登录用户的写操作，不该开前置口子。
//
// 这是「不装任何本地脚本」的主路径：Trae 只接受 127.0.0.1 回调，
// 浏览器跳过去必然打不开，但地址栏里的 URL 带着 authCodeInfo，
// 粘回来即可完成。
func (s *Server) adminTraeLoginComplete(w http.ResponseWriter, r *http.Request) {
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
		apiOK(w, map[string]any{
			"status": "failed",
			"error":  strOf(res, "error"),
		})
	default:
		apiOK(w, map[string]any{"status": "waiting"})
	}
}

// adminTraeLoginCallback 浏览器扫码后的回调页
//
// 这个接口被用户浏览器直接打开（不是 XHR），所以返回 HTML 而不是 JSON——
// 返回 JSON 会让用户看到一个裸 JSON 页面，不知道发生了什么。
//
// 把**原始查询串**整体交给 App 层解析（不在这里挑字段）：
// 官方回调里授权码藏在 authCodeInfo 这个 JSON 字符串里，而不是裸 code 参数；
// 且需要先 decodeURIComponent 一次再解析。这些细节集中在 TraeLoginCallback，
// HTTP 层只负责把原始串递过去。
func (s *Server) adminTraeLoginCallback(w http.ResponseWriter, r *http.Request) {
	rawQuery := r.URL.RawQuery
	// 少数网关会把整串再包一层，这里解一次便于 App 层统一处理
	if d, err := url.QueryUnescape(rawQuery); err == nil && d != "" && strings.Contains(d, "=") {
		rawQuery = d
	}
	ok, msg := s.App.TraeLoginCallback(rawQuery)
	writeHTML(w, traeLoginCallbackHTML(ok, msg))
}
