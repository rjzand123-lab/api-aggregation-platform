// Trae 扫码登录 HTTP 层的纯工具函数：HTML 输出、对外地址推导、内网判定。
//
// 从 admin-trae-login.go 拆出（原文件 257 行，超过 240 行死线）。
// 拆分的依据是职责而不是行数：本文件里的函数都**不碰请求处理流程**，
// 只做「给定输入算出输出」的判定与拼装，改动风险与影响面和 HTTP
// 处理器完全不同，分开后两者的评审范围互不污染。
//
// 安全：isPrivateHost 是登录回调的内网边界——内网地址不能作为回调交给
// Trae 授权页（用户手机打不开），因此它是安全语义的一部分，搬迁时逐字
// 未改。publicBaseURL 同样如此：配置优先于请求头推导的顺序不能反。

package httpsrv

import (
	"html"
	"net/http"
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
