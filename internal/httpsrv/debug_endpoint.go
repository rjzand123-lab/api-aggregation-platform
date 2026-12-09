// 本机诊断端点（/debug/sources）与「请求是否真来自本机」的判定。
//
// 从 server.go 拆出（原文件 207 行）。拆分依据：本文件只服务运维排查——
// 「谁能看内部结构」的判定规则（转发头 + 回环）与路由装配、健康检查无关。
package httpsrv

import (
	"aiapigo/internal/app"
	"net"
	"net/http"
	"strings"
)

// handleDebugSources 仅本机可用的诊断端点：列出当前生效源与其模型（排查「列表比 PHP 少」）
//
// 判定口径（全地址监听后必须成立）：
//   - 直连：RemoteAddr 必须是回环
//   - 经反向代理：RemoteAddr 会是 127.0.0.1（nginx 与本服务同机），
//     单看 RemoteAddr 会把公网流量当成「本机」，内部结构就泄露了。
//     因此只要出现任何转发头（X-Real-IP / X-Forwarded-For / Forwarded），
//     就改为按解析出的真实客户端 IP 判定，非回环一律 404。
func (s *Server) handleDebugSources(w http.ResponseWriter, r *http.Request) {
	// 只读端点：除 GET/HEAD 外一律 405（2026-12-09 审查 5.2 补的一条）。
	// 顺序放在来源判定之前——方法错误与来源无关，先答方法能让本机运维
	// 直接用 curl -X POST 看到明确原因，而不是一个容易被误读成「路径不存在」的 404。
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		http.Error(w, "只支持 GET / HEAD", http.StatusMethodNotAllowed)
		return
	}
	if !s.isLoopbackRequest(r) {
		http.NotFound(w, r)
		return
	}
	rows := s.App.SourcesEnabled()
	out := make([]map[string]any, 0, len(rows))
	for _, src := range rows {
		out = append(out, map[string]any{
			"id":     intOfAny(src, "id"),
			"name":   strOf(src, "name"),
			"tier":   intOfAny(src, "tier"),
			"models": strOf(src, "models"),
			"caps":   len(s.App.SourceCaps(intOfAny(src, "id"))),
		})
	}
	writeJSON(w, 200, map[string]any{"count": len(out), "sources": out})
}

// isLoopbackRequest 判断请求是否真正来自本机。
//
// 为什么不能只看 RemoteAddr：服务改成 0.0.0.0 全地址监听后，nginx 反向代理
// 转进来的公网请求 RemoteAddr 同样是 127.0.0.1，只看它等于对本机以外的
// 所有人放行诊断端点。
//
// 判定：回环直连 **且** 不带任何转发头。带转发头就说明经过了代理，
// 来源已不可信，一律拒绝。
//
// 这里刻意不调 app.ResolveClientIP：它在 cdn_mode=off（默认）时会直接返回
// RemoteAddr，也就是 nginx 的 127.0.0.1，反而把代理请求判成本机——那正是
// 要防的泄露路径。诊断端点只服务本机运维，宁严勿宽。
//
// 2026-12-09 收紧（审查 5.2）：原判定只有「无转发头 + RemoteAddr 回环」，
// 纯 TCP 转发（FRP/frp 之类，不改写头）会把公网请求伪装成本机直连。
// 现在改成一个**否定式白名单**：只要出现任何一个不像「本机直连」的信号就拒。
//   - RemoteAddr 必须是回环（仍保留，这是必要条件）
//   - 任何 X-Forwarded-* / X-Real-IP / Forwarded / CF-* 头 → 拒
//   - 出现 Via 头（任何代理都会加，纯 TCP 转发不会）→ 拒
//   - Host 不是回环地址或 localhost → 拒（直连本机时客户端不会填公网域名）
//
// 这套判定仍然不能百分百区分「本机进程」与「本机端口转发」——那需要内核级
// 对端信息，HTTP 层拿不到。它把可利用面从「任意 TCP 转发」收窄到
// 「必须在本机主动伪造 Host 且不带任何代理头」，同时方法限定为只读。
func (s *Server) isLoopbackRequest(r *http.Request) bool {
	if hasForwardHeaders(r.Header) || hasAnyProxyHeader(r.Header) {
		return false
	}
	if r.Header.Get("Via") != "" {
		return false
	}
	if !isLoopbackHost(r.Host) {
		return false
	}
	return isLoopbackIP(app.IPNormalize(r.RemoteAddr))
}

// isLoopbackHost Host 头是否为回环地址或 localhost（可带端口）
//
// 空 Host（HTTP/1.0 无 Host 头）一律视为不通过：诊断端点只服务本机运维，
// 正常客户端不会省掉 Host。
func isLoopbackHost(host string) bool {
	if host == "" {
		return false
	}
	h := host
	// 去掉端口：IPv6 是 [::1]:8080 形式，普通是 127.0.0.1:8080
	if strings.HasPrefix(h, "[") {
		if i := strings.LastIndex(h, "]"); i > 0 {
			h = h[1:i]
		}
	} else if i := strings.LastIndex(h, ":"); i >= 0 {
		h = h[:i]
	}
	h = strings.ToLower(strings.TrimSpace(h))
	if h == "localhost" {
		return true
	}
	return isLoopbackIP(h)
}

// hasAnyProxyHeader 除 hasForwardHeaders 之外、诊断端点也视为「经过代理」的头
//
// 单独列一份而不是往 hasForwardHeaders 里加：那个函数还被自用模式的
// selfUseShrink 复用（见 selfuseguard.go:40），改它会顺带改变后台页面隐藏
// 的口径。这里只收紧诊断端点，影响面可控。
//
// 这些头都是反代/隧道自动附加的，本机直连（curl / 本机进程）不会带。
func hasAnyProxyHeader(h http.Header) bool {
	return h.Get("X-Forwarded-Host") != "" ||
		h.Get("X-Forwarded-Proto") != "" ||
		h.Get("X-Forwarded-Port") != "" ||
		h.Get("True-Client-IP") != "" ||
		h.Get("X-Client-IP") != ""
}

// hasForwardHeaders 是否携带任何反代转发头
func hasForwardHeaders(h http.Header) bool {
	return h.Get("X-Real-IP") != "" ||
		h.Get("X-Forwarded-For") != "" ||
		h.Get("Forwarded") != "" ||
		h.Get("CF-Connecting-IP") != ""
}

// isLoopbackIP 是否为回环地址（含 IPv6 ::1）
func isLoopbackIP(ip string) bool {
	if ip == "" {
		return false
	}
	parsed := net.ParseIP(ip)
	if parsed == nil {
		return false
	}
	return parsed.IsLoopback()
}
