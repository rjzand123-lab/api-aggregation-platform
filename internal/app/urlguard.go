// 出站 URL 安全守卫（SSRF 防护）。
//
// 为什么必须有这一层：API 源功能本质是「用户填一个地址，服务器去请求」，
// 没有校验时用户可以让服务器访问它自己的内网：
//   - http://127.0.0.1:6379        本机 Redis
//   - http://169.254.169.254/...   云厂商元数据（内含临时凭据，可提权整机）
//   - http://192.168.x.x:8500      局域网其它服务
//   - file:///etc/passwd           本地文件读取
//   - gopher://...                 任意 TCP 协议（打 Redis/Memcached）
//
// 判定分两层，缺一不可：
//  1. 字面量层：协议必须 http/https；主机名/字面 IP 不得落在内网网段
//  2. 解析层：对域名做 DNS 解析，任一解析结果落在内网同样拒绝
//     （防止 attacker.com 解析到 127.0.0.1 绕过第 1 层）
//
// 已知残留风险（明确记录，不假装解决）：
//
//	DNS Rebinding —— 校验时解析到公网、请求时解析到内网。彻底修复需要在
//	建立连接时固定已校验的 IP（自定义 Dialer + 校验通过的地址白名单），
//	本次不引入；当前两层校验已挡住直接 IP 与静态域名解析两类攻击。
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
		// 解析失败/超时：按「无法证明是内网」放行，由真正的请求自然失败。
		// 这与 PHP 侧行为一致（timeout getent 失败即放行），
		// 目的是不让一个不存在的域名把请求卡住数十秒。
		return ""
	}
	for _, a := range addrs {
		if isPrivateIP(a.IP) {
			return "该域名解析到内网/保留地址，已被拒绝"
		}
	}
	return ""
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
		"100.64.0.0/10",  // CGNAT
		"192.0.0.0/24",   // IETF 协议分配
		"192.0.2.0/24",   // TEST-NET-1
		"198.18.0.0/15",  // benchmark
		"198.51.100.0/24", // TEST-NET-2
		"203.0.113.0/24", // TEST-NET-3
		"224.0.0.0/4",    // 组播
		"240.0.0.0/4",    // 保留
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
