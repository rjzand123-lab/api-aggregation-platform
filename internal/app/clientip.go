// 客户端真实 IP 解析（CDN / 反向代理场景）。
//
// 对齐 PHP common/client-ip.php。信任边界（防伪造，必须遵守）：
//   - 只有来源地址落在受信 CDN/代理网段内，才采信透传头
//   - 否则一律用来源地址，避免攻击者直连源站伪造 X-Forwarded-For 绕过 IP 限速
//
// 配置（settings 表）：
//   cdn_mode          off(默认) | cloudflare | proxy
//   cdn_trusted_cidrs 自定义受信网段，逗号分隔；cloudflare 模式为空时用内置 CF 网段
//   cdn_ip_header     proxy 模式读取的头，默认 x-forwarded-for
//   cdn_trust_all     1=不校验来源网段（仅限全站强制走同一 CDN 且有其他防护时使用）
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

// ResolveClientIP 解析真实客户端 IP
//
// fallback 是直接来源地址。headers 允许为 nil（此时只用 fallback）。
func ResolveClientIP(headers http.Header, fallback string, a *App, _ any) string {
	remote := IPNormalize(fallback)
	if remote == "" {
		return fallback
	}
	if a == nil {
		return remote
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
