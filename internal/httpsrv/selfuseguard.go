// 自用模式的请求级判定（2026-11-24）
//
// 为什么不直接用 App.SelfUseModeOn：还要叠加「强制完整形态」的两条豁免
// （开关文件 / 内网来源 IP）。集中在这里，保证静态层、接口层、公开接口
// 三处口径完全一致——任何一处漏掉豁免，都会导致「外网进不去」或
// 「内网还被拦」。
package httpsrv

import (
	"net/http"
	"strings"

	"aiapigo/internal/app"
)

// selfUseShrink 本次请求是否应按「精简形态」处理
//
// 判定顺序：
//  1. 开关没开 → 不精简（原样）
//  2. 开关文件存在 → 不精简（管理员在外网临时恢复）
//  3. 来源是内网/回环 → 不精简（家里局域网访问自动完整）
//  4. 其余 → 精简
func (s *Server) selfUseShrink(r *http.Request) bool {
	if s == nil || s.App == nil {
		return false
	}
	if !s.App.SelfUseModeOn() {
		return false
	}
	// 用 ResolveClientIP 而非直接读头：前者只在来源网段受信时才采信透传头，
	// 无法被伪造（限速与自用模式必须同一口径）。
	ip := app.ResolveClientIP(r.Header, r.RemoteAddr, s.App, nil)
	// 回环 + 任意转发头 = 请求经过本机反向代理，真实客户端在公网。
	//
	// 生产部署就是 nginx 同机反代（proxy_pass http://127.0.0.1:23188），
	// RemoteAddr 恒为 127.0.0.1、且 nginx 一定带上 X-Real-IP/X-Forwarded-For。
	// 不排除这种组合，内网豁免会把所有公网请求都判成「本机运维」，
	// 自用模式等于没开（实测隐藏页仍 200）。口径与 server.go 的
	// isLoopbackRequest 完全一致：回环直连且不带任何转发头才是真本机。
	loopbackViaProxy := hasForwardHeaders(r.Header) && isLoopbackIP(app.IPNormalize(r.RemoteAddr))
	return !s.App.SelfUseBypassActive(ip, loopbackViaProxy)
}

// selfUseHidesAdminPath 自用模式下该路径是否属于「应隐藏的后台页面」
//
// 为什么不能直接用完整路径匹配：后台目录名可变（yqapi → 任意名字），
// 全局规则要求「目录名即路径，改目录名即换路径，禁止写死后台路径字符串」。
// 这里先用 admindir 探测出真实后台目录名，再比对目录内的文件名，
// 目录改名后隐藏规则自动跟随，不会静默失效。
func (s *Server) selfUseHidesAdminPath(p string) bool {
	dir := s.AdminDirName()
	if dir == "" {
		return false
	}
	prefix := "/" + dir + "/"
	if !strings.HasPrefix(p, prefix) {
		return false
	}
	return app.SelfUseHidesAdminFile(strings.TrimPrefix(p, prefix))
}
