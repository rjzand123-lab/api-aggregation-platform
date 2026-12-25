// 出站 URL 安全守卫（SSRF 防护）。
//
// 详细决策记录已移入知识库与提交说明。
package app

import (
	"context"
	"errors"
	"net"
	"net/url"
	"strings"
	"time"
)

// UrlGuardAllowedPorts 允许的上游端口白名单（未写端口时按协议默认 80/443）
var UrlGuardAllowedPorts = map[int]bool{80: true, 443: true, 3000: true, 8000: true, 8080: true, 8443: true}

// UrlGuardDenyDomainSuffixes 已知「把 IP 编码进域名」的通配 DNS 服务一律拒绝
var UrlGuardDenyDomainSuffixes = []string{
	"nip.io", "sslip.io", "xip.io", "localtest.me", "lvh.me",
	"vcap.me", "1.0.0.127.in-addr.arpa", "traefik.me", "rbndr.us",
}

// UrlGuardError 校验 URL，返回空串表示通过；否则返回可展示给用户的原因。
//
// label 用于拼错误文案（如「API 地址」「余额查询URL」）。
func UrlGuardError(rawURL, label string) string {
	if strings.TrimSpace(rawURL) == "" {
		return label + "不能为空"
	}
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil {
		return label + "格式不正确"
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return label + "只支持 http/https 协议"
	}
	host := u.Hostname()
	if host == "" {
		return label + "格式不正确"
	}
	port := 0
	if p := u.Port(); p != "" {
		n, ok := toIntStrict(p)
		if !ok || !UrlGuardAllowedPorts[n] {
			return label + "端口不被允许（可用端口：80/443/3000/8000/8080/8443）"
		}
		port = n
	}
	if port == 0 {
		if scheme == "https" {
			port = 443
		} else {
			port = 80
		}
	}
	return urlHostIsPrivate(host)
}

// urlHostIsPrivate 判定主机名或 IP 字面量是否指向内网/保留地址
func urlHostIsPrivate(host string) string {
	h := strings.ToLower(strings.Trim(strings.TrimSpace(host), "[]"))
	if h == "" {
		return "地址不能为空"
	}
	// 明显本地名
	if h == "localhost" || strings.HasSuffix(h, ".localhost") {
		return "不允许指向本机地址"
	}
	// 单标签主机名（不含点）在部分环境会走 search domain 解析到内网，一律拒绝
	if !strings.Contains(h, ".") && net.ParseIP(h) == nil {
		return "不允许使用单标签主机名"
	}
	// 通配 DNS 服务（1.2.3.4.nip.io 等）是 SSRF 常用绕过手段
	for _, suffix := range UrlGuardDenyDomainSuffixes {
		if h == suffix || strings.HasSuffix(h, "."+suffix) {
			return "不允许使用该域名（可把 IP 编码进域名，常被用于绕过内网限制）"
		}
	}

	// 字面 IP：直接判定
	if ip := net.ParseIP(h); ip != nil {
		if isPrivateIP(ip) {
			return "不允许指向内网/保留地址"
		}
		return ""
	}

	// 解析层：对域名做 DNS 解析后再判一次
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	addrs, err := net.DefaultResolver.LookupIPAddr(ctx, h)
	if err != nil || len(addrs) == 0 {
		// 2026-12-19 审查修复：解析失败/超时一律拒绝，不再放行
		return "域名解析失败，无法确认目标地址是否安全"
	}
	for _, a := range addrs {
		if isPrivateIP(a.IP) {
			return "该域名解析到内网/保留地址，已被拒绝"
		}
	}
	return ""
}

// guardedDialContext 拨号前解析目标地址并拒绝内网/保留地址
//
// 目的：堵住 DNS Rebinding —— 保存时校验解析到公网，真正请求时域名被切到内网。
// 连接建立时再查一次，且直接对解析出的 IP 建立连接，避免「查的是 A、连的是 B」。
func guardedDialContext(ctx context.Context, network, addr string) (net.Conn, error) {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return nil, err
	}
	d := &net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second}
	if ip := net.ParseIP(host); ip != nil {
		if isPrivateIP(ip) {
			return nil, errors.New("目标地址属于内网/保留地址，已拒绝连接")
		}
		return d.DialContext(ctx, network, net.JoinHostPort(ip.String(), port))
	}
	ips, err := net.DefaultResolver.LookupIPAddr(ctx, host)
	if err != nil || len(ips) == 0 {
		return nil, errors.New("域名解析失败，无法确认目标地址是否安全")
	}
	for _, ipa := range ips {
		if isPrivateIP(ipa.IP) {
			return nil, errors.New("域名解析到内网/保留地址，已拒绝连接")
		}
	}
	// IPv4 优先：部分服务器 IPv6 出口不可达（日志里的 connect: permission denied），
	// 按解析顺序取第一个会把可用请求打到一个坏地址上。下面的逐个尝试还兜住
	// 单个地址建连失败的情况，避免整次请求直接失败。
	ordered := make([]net.IP, 0, len(ips))
	for _, ipa := range ips {
		if ipa.IP.To4() != nil {
			ordered = append(ordered, ipa.IP)
		}
	}
	for _, ipa := range ips {
		if ipa.IP.To4() == nil {
			ordered = append(ordered, ipa.IP)
		}
	}
	var lastErr error
	for _, ip := range ordered {
		conn, err := d.DialContext(ctx, network, net.JoinHostPort(ip.String(), port))
		if err == nil {
			return conn, nil
		}
		lastErr = err
		if ctx.Err() != nil {
			break
		}
	}
	return nil, lastErr
}

// isPrivateIP IP 是否属于内网/保留/不可路由
func isPrivateIP(ip net.IP) bool {
	// 回环
	if ip.IsLoopback() {
		return true
	}
	// 链路本地（含 169.254.169.254 云元数据）
	if ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() {
		return true
	}
	// 未指定地址（0.0.0.0 / ::）
	if ip.IsUnspecified() {
		return true
	}
	// 组播
	if ip.IsMulticast() {
		return true
	}
	// 私网网段
	for _, netw := range privateNets {
		if netw.Contains(ip) {
			return true
		}
	}
	// IPv4 映射的 IPv6（::ffff:127.0.0.1）要按 IPv4 再判一次
	if v4 := ip.To4(); v4 != nil && !ip.Equal(v4) {
		return isPrivateIP(v4)
	}
	return false
}

// privateNets 私网与保留网段
var privateNets = func() []*net.IPNet {
	cidrs := []string{
		"10.0.0.0/8",
		"172.16.0.0/12",
		"192.168.0.0/16",
		"127.0.0.0/8",
		"169.254.0.0/16",
		"100.64.0.0/10",   // CGNAT
		"192.0.0.0/24",    // IETF 协议分配
		"192.0.2.0/24",    // TEST-NET-1
		"198.18.0.0/15",   // benchmark
		"198.51.100.0/24", // TEST-NET-2
		"203.0.113.0/24",  // TEST-NET-3
		"224.0.0.0/4",     // 组播
		"240.0.0.0/4",     // 保留
		"::1/128",
		"fc00::/7",  // IPv6 ULA
		"fe80::/10", // IPv6 链路本地
	}
	out := make([]*net.IPNet, 0, len(cidrs))
	for _, c := range cidrs {
		if _, n, err := net.ParseCIDR(c); err == nil {
			out = append(out, n)
		}
	}
	return out
}()

// ErrURLGuard URL 校验失败
var ErrURLGuard = errors.New("app: URL 未通过安全校验")
