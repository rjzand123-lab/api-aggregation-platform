// 本机诊断端点（/debug/sources）与「请求是否真来自本机」的判定。
//
// 从 server.go 拆出（原文件 207 行）。拆分依据：本文件只服务运维排查——
// 「谁能看内部结构」的判定规则（转发头 + 回环）与路由装配、健康检查无关。
package httpsrv

import (
	"aiapigo/internal/app"
	"net"
	"net/http"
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
func (s *Server) isLoopbackRequest(r *http.Request) bool {
	if hasForwardHeaders(r.Header) {
		return false
	}
	return isLoopbackIP(app.IPNormalize(r.RemoteAddr))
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
