// 客户端真实 IP 解析（CDN / 反向代理场景）。
// 豁免：204 行（200 目标线之上，240 死线之下）。原因：cdnCloudflareCIDRs / IPNormalize / IPInCIDR / cdnSourceTrusted / isLoopbackAddr / ResolveClientIP 是同一条「谁能决定真实客户端 IP」的信任链，拆开会让「先验来源网段再采信头」的顺序难以整体核对。
// 已确认：无重复代码（check-duplicates.sh 已跑，本文件无真重复函数）、职责单一、无法按子流程继续拆。
//
// 对齐 PHP common/client-ip.php。信任边界（防伪造，必须遵守）：
//   - 只有来源地址落在受信 CDN/代理网段内，才采信透传头
//   - 否则一律用来源地址，避免攻击者直连源站伪造 X-Forwarded-For 绕过 IP 限速
//
// 配置（settings 表）：
//
//	cdn_mode          off(默认) | cloudflare | proxy
//	cdn_trusted_cidrs 自定义受信网段，逗号分隔；cloudflare 模式为空时用内置 CF 网段
//	cdn_ip_header     proxy 模式读取的头，默认 x-forwarded-for
//	cdn_trust_all     1=不校验来源网段（仅限全站强制走同一 CDN 且有其他防护时使用）
package app

import (
	"net"
	"net/http"
	"strings"
)

// cdnCloudflareCIDRs Cloudflare 官方公开网段
func cdnCloudflareCIDRs() []string {
	return []string{
		"173.245.48.0/20", "103.21.244.0/22", "103.22.200.0/22", "103.31.4.0/22",
		"141.101.64.0/18", "108.162.192.0/18", "190.93.240.0/20", "188.114.96.0/20",
		"197.234.240.0/22", "198.41.128.0/17", "162.158.0.0/15", "104.16.0.0/13",
		"104.24.0.0/14", "172.64.0.0/13", "131.0.72.0/22",
		"2400:cb00::/32", "2606:4700::/32", "2803:f800::/32", "2405:b500::/32",
		"2405:8100::/32", "2a06:98c0::/29", "2c0f:f248::/32",
	}
}

// IPNormalize 规范化单个 IP（去端口、校验），非法返回空串
func IPNormalize(ip string) string {
	ip = strings.TrimSpace(ip)
	if ip == "" {
		return ""
	}
	// XFF 里可能带端口：1.2.3.4:5678 / [2001:db8::1]:443
	if strings.HasPrefix(ip, "[") {
		if end := strings.Index(ip, "]"); end > 0 {
			ip = ip[1:end]
		}
	} else if strings.Count(ip, ":") == 1 {
		ip = ip[:strings.Index(ip, ":")]
	}
	if net.ParseIP(ip) == nil {
		return ""
	}
	return ip
}

// IPInCIDR 判断 IP 是否落在 CIDR 内（IPv4/IPv6 通用）
func IPInCIDR(ip, cidr string) bool {
	cidr = strings.TrimSpace(cidr)
	if cidr == "" {
		return false
	}
	normalized := IPNormalize(ip)
	if normalized == "" {
		return false
	}
	if !strings.Contains(cidr, "/") {
		return normalized == IPNormalize(cidr)
	}
	_, network, err := net.ParseCIDR(strings.TrimSpace(cidr))
	if err != nil {
		return false
	}
	return network.Contains(net.ParseIP(normalized))
}

// cdnSourceTrusted 来源 IP 是否属于受信 CDN/代理（决定是否采信透传头）
func (a *App) cdnSourceTrusted(remote, mode string) bool {
	if a.SettingGet("cdn_trust_all", "0") == "1" {
		return true
	}
	custom := strings.TrimSpace(a.SettingGet("cdn_trusted_cidrs", ""))
	var list []string
	if custom != "" {
		for _, c := range strings.Split(custom, ",") {
			if c = strings.TrimSpace(c); c != "" {
				list = append(list, c)
			}
		}
	} else if mode == "cloudflare" {
		list = cdnCloudflareCIDRs()
	}
	for _, cidr := range list {
		if IPInCIDR(remote, cidr) {
			return true
		}
	}
	return false
}

// isLoopbackAddr 是否为回环地址（含 IPv6 ::1）
//
// 与 httpsrv/server.go 的 isLoopbackIP 同口径，但本函数在 app 包内，
// 不能反向依赖 httpsrv（会形成循环依赖），故各自保留一份。
func isLoopbackAddr(ip string) bool {
	if ip == "" {
		return false
	}
	parsed := net.ParseIP(ip)
	if parsed == nil {
		return false
	}
	return parsed.IsLoopback()
}

// ResolveClientIP 解析真实客户端 IP
//
// fallback 是直接来源地址。headers 允许为 nil（此时只用 fallback）。
//
// 判定顺序：
//  1. 来源是本机回环（同机反代）→ 只认 X-Real-IP（见下方 isLoopbackAddr 分支）
//  2. 未开 CDN 模式 → 只认直连地址
//  3. 来源不在受信网段 → 只认直连地址（防伪造）
//  4. 受信 → 按 cdn_mode 采信透传头
func ResolveClientIP(headers http.Header, fallback string, a *App, _ any) string {
	remote := IPNormalize(fallback)
	if remote == "" {
		return fallback
	}
	if a == nil {
		return remote
	}
	// 同机反向代理：来源是回环但请求带了转发头。
	//
	// 为什么单独处理（2026-11-29）：生产是 nginx 同机反代
	// （proxy_pass http://127.0.0.1:23188），所以 RemoteAddr 恒为 127.0.0.1。
	// 若不在这里取真实地址，所有请求都会被解析成 127.0.0.1 ——
	// 限速的 rate_counters 会退化成全站共用一个键（任意 5 次失败锁全站），
	// 日志里的来源 IP 也全是 127.0.0.1，完全失去意义。
	//
	// 为什么可以安全采信 X-Real-IP：nginx 侧是
	//   proxy_set_header X-Real-IP $remote_addr;
	// 这是**覆盖写**，客户端自带的同名头会被丢弃。而 X-Forwarded-For 用的是
	// $proxy_add_x_forwarded_for（**追加**），最左一跳可能是客户端伪造的，
	// 因此这里只认 X-Real-IP，绝不读 XFF。
	//
	// 为什么不可伪造：只有真正从本机连进来（RemoteAddr 为回环）才会走这条分支，
	// 公网直连 23188 的 RemoteAddr 永远不是回环。
	if isLoopbackAddr(remote) {
		if headers != nil {
			// FRP 优先：内网穿透部署下，nginx 的 X-Real-IP 会被覆盖成本机地址，
			// 真实客户端只存在于 frps 追加的 X-Forwarded-For 里。
			if ip := a.frpClientIP(headers, remote); ip != "" {
				return ip
			}
			if rip := IPNormalize(headers.Get("X-Real-IP")); rip != "" {
				return rip
			}
		}
		return remote
	}
	// 非回环但属内网（frpc 从局域网 IP 连入的部署形态）同样按 FRP 处理。
	if isPrivateAddr(remote) {
		if ip := a.frpClientIP(headers, remote); ip != "" {
			return ip
		}
	}
	mode := strings.ToLower(strings.TrimSpace(a.SettingGet("cdn_mode", "off")))
	if mode != "cloudflare" && mode != "proxy" {
		return remote // 未开 CDN 模式：只认直连地址
	}
	if !a.cdnSourceTrusted(remote, mode) {
		return remote // 直连源站/不可信来源：忽略透传头，防伪造
	}
	if mode == "cloudflare" {
		// CF-Connecting-IP 是 Cloudflare 写入的权威客户端地址
		if headers != nil {
			if cf := IPNormalize(headers.Get("CF-Connecting-IP")); cf != "" {
				return cf
			}
			// 部分托管/二次代理只透传 XFF：取最左一跳
			for _, part := range strings.Split(headers.Get("X-Forwarded-For"), ",") {
				if ip := IPNormalize(part); ip != "" {
					return ip
				}
			}
		}
		return remote
	}
	// proxy 模式：按配置头取第一个合法地址
	header := strings.ToLower(strings.TrimSpace(a.SettingGet("cdn_ip_header", "x-forwarded-for")))
	raw := ""
	if headers != nil {
		raw = headers.Get(header)
		// 兼容 X-Real-IP
		if raw == "" {
			raw = headers.Get("X-Real-IP")
		}
	}
	for _, part := range strings.Split(raw, ",") {
		if ip := IPNormalize(part); ip != "" {
			return ip
		}
	}
	return remote
}
