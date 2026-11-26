// Trae 扫码登录的 HTTP 层：发起 / 轮询 / 浏览器回调。
//
// 从 adminrelay.go 拆出独立文件（原文件已接近 200 行上限，且这组路由
// 与「渠道增删改」职责不同）。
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
	"html"
	"net/http"
	"net/url"
	"strings"

	"aiapigo/internal/app"
)

// writeHTML 输出一段 HTML（回调页专用）
func writeHTML(w http.ResponseWriter, body string) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	w.Write([]byte(body))
}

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
	data, errMsg := s.App.TraeLoginStart(sid, publicBaseURL(s.App, r), region)
	if errMsg != "" {
		apiErr(w, "发起 Trae 登录失败："+errMsg, 400)
		return
	}
	apiOK(w, data)
}

// publicBaseURL 推导本站对外可访问的地址（用于登录回调）
//
// 顺序：settings.site_url（管理员显式配置）→ 请求 Host（但**排除内网地址**）。
//
// 为什么必须排除内网：回调地址要交给 Trae 授权页，它和用户手机都要能打开。
// 实测踩过：管理员通过 192.168.2.4 访问后台时，按 Host 推导出
// https://192.168.2.4/... ，Trae 直接判为不可用并报「网络错误」——
// 而且即便授权成功，手机扫码后也跳不回内网 IP。
// 所以内网地址不能作为回调，宁可明确报错让管理员去配 site_url。
func publicBaseURL(a *app.App, r *http.Request) string {
	if v := strings.TrimSpace(a.SettingGet("site_url", "")); v != "" {
		return strings.TrimRight(v, "/")
	}
	host := strings.TrimSpace(r.Header.Get("X-Forwarded-Host"))
	if host == "" {
		host = strings.TrimSpace(r.Host)
	}
	if host == "" {
		return ""
	}
	// 去掉端口后再判内网：192.168.2.4:8080 同样是内网
	hostOnly := host
	if i := strings.LastIndex(hostOnly, ":"); i > 0 && !strings.Contains(hostOnly[i:], "]") {
		hostOnly = hostOnly[:i]
	}
	if isPrivateHost(hostOnly) {
		return ""
	}
	proto := strings.TrimSpace(r.Header.Get("X-Forwarded-Proto"))
	if proto == "" {
		proto = "https"
		if strings.HasSuffix(host, ":80") {
			proto = "http"
		}
	}
	return proto + "://" + host
}

// isPrivateHost 判断是否内网/回环地址（这些不能作为登录回调）
func isPrivateHost(host string) bool {
	h := strings.ToLower(strings.TrimSpace(host))
	if h == "" || h == "localhost" {
		return true
	}
	// IPv4 字面量
	parts := strings.Split(h, ".")
	if len(parts) == 4 {
		var n [4]int
		ok := true
		for i, p := range parts {
			v := 0
			if p == "" {
				ok = false
				break
			}
			for _, c := range p {
				if c < '0' || c > '9' {
					ok = false
					break
				}
				v = v*10 + int(c-'0')
			}
			if !ok || v > 255 {
				ok = false
				break
			}
			n[i] = v
		}
		if ok {
			// 10.x / 172.16-31.x / 192.168.x / 127.x / 169.254.x / 0.x
			if n[0] == 10 || n[0] == 127 || n[0] == 0 || (n[0] == 169 && n[1] == 254) {
				return true
			}
			if n[0] == 192 && n[1] == 168 {
				return true
			}
			if n[0] == 172 && n[1] >= 16 && n[1] <= 31 {
				return true
			}
			return false
		}
	}
	// IPv6 回环/链路本地
	if strings.HasPrefix(h, "[::1]") || strings.HasPrefix(h, "::1") ||
		strings.HasPrefix(h, "fe80:") || strings.HasPrefix(h, "fc") || strings.HasPrefix(h, "fd") {
		return true
	}
	return false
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

// traeLoginCallbackHTML 回调结果页（极简内联样式，不依赖任何静态资源）
//
// 为什么不用 JSON：这是浏览器直接打开的页面，用户需要一个能看懂的提示。
// 样式内联且不含外部请求——回调页不该再引入任何加载失败的可能。
func traeLoginCallbackHTML(ok bool, msg string) string {
	title := "授权失败"
	icon := "✕"
	color := "#e0685f"
	if ok {
		title = "授权成功"
		icon = "✓"
		color = "#4fd69a"
	}
	return `<!doctype html><html lang="zh-CN"><head><meta charset="utf-8">
<meta name="viewport" content="width=device-width,initial-scale=1">
<title>` + title + ` - Trae 登录</title>
<style>
  body{margin:0;min-height:100vh;display:flex;align-items:center;justify-content:center;
    background:#0f1115;color:#e6e8eb;font:15px/1.6 -apple-system,"Segoe UI",sans-serif}
  .box{max-width:420px;padding:32px 28px;text-align:center;border-radius:14px;
    background:rgba(255,255,255,.05);border:1px solid rgba(255,255,255,.10);
    backdrop-filter:blur(12px);box-shadow:0 8px 32px rgba(0,0,0,.4)}
  .icon{font-size:42px;line-height:1;color:` + color + `;margin-bottom:14px}
  h1{font-size:18px;margin:0 0 10px;font-weight:600}
  p{margin:0;color:#9aa3ad;font-size:13.5px;word-break:break-all}
</style></head><body>
<div class="box">
  <div class="icon">` + icon + `</div>
  <h1>` + title + `</h1>
  <p>` + html.EscapeString(msg) + `</p>
  <p style="margin-top:16px">可以关闭本页，回到管理后台查看结果。</p>
</div></body></html>`
}
