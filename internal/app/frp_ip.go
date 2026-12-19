// FRP 内网穿透下的真实客户端 IP 解析。
//
// 链路：用户 → frps → frpc → nginx → Go；每跳追加 XFF。
// 最左可伪造、最右是本机，可信的是从右往左第一个非内网地址。
package app

import (
	"net"
	"net/http"
	"strings"
)

// SettingFRPMode FRP 内网穿透模式开关（settings 键），默认开启。
// 关掉会让所有请求退化成同一个内网 IP，按 IP 限速失效。
const SettingFRPMode = "frp_mode"

// frpClientIP 从 FRP 链路中解析真实客户端 IP；不适用或不可信时返回空串。
// 只在本机/内网来源时走此分支，且从右往左取，客户端伪造值会被挤到左边。
func (a *App) frpClientIP(headers http.Header, remote string) string {
	if headers == nil {
		return ""
	}
	// 开关关闭时不做任何推断，行为与改造前一致
	if a.SettingGet(SettingFRPMode, "1") != "1" {
		return ""
	}
	raw := strings.TrimSpace(headers.Get("X-Forwarded-For"))
	if raw == "" {
		return ""
	}
	parts := strings.Split(raw, ",")

	// 从右往左跳过本机/内网、CDN 回源节点和阿里云边缘节点，取第一个可信地址。
	// 不取最左是因为客户端可自带 XFF 伪造。
	for i := len(parts) - 1; i >= 0; i-- {
		ip := IPNormalize(parts[i])
		if ip == "" {
			continue
		}
		if ip == remote || isPrivateAddr(ip) || isLoopbackAddr(ip) {
			continue // 本机 / 内网：我们自己这一侧
		}
		if a.isCDNNodeIP(ip) {
			continue // CDN 回源节点：所有用户共用，不能当限速键
		}
		if isAliyunEdgeIP(ip) {
			continue // 阿里云全球边缘节点：所有用户共用，不能当限速键
		}
		if isCloudflareEdgeIP(ip) {
			continue // Cloudflare 边缘节点：所有用户共用，不能当限速键
		}
		return ip
	}
	return ""
}

// isCloudflareEdgeIP 判断地址是否属于 Cloudflare 边缘节点。
// 无条件跳过：后续接入 Cloudflare 时，不能把边缘节点当成用户 IP。
func isCloudflareEdgeIP(ip string) bool {
	for _, cidr := range cdnCloudflareCIDRs() {
		if IPInCIDR(ip, cidr) {
			return true
		}
	}
	return false
}

// isCDNNodeIP 该地址是否属于 CDN 回源节点（由众多用户共用）。
// 优先用显式配置 cdn_trusted_cidrs；cloudflare 模式未配置时用内置 CF 网段。
func (a *App) isCDNNodeIP(ip string) bool {
	// 2026-12-19 审查修复：阿里云边缘节点与 Cloudflare 边缘节点一样属于
	// 「所有用户共用的 CDN 节点」，不依赖 cdn_mode 开关，统一排除
	if isAliyunEdgeIP(ip) {
		return true
	}
	mode := strings.ToLower(strings.TrimSpace(a.SettingGet("cdn_mode", "off")))
	if mode != "cloudflare" && mode != "proxy" {
		return false // 未启用 CDN 模式：不存在 CDN 节点概念
	}
	// 显式配置优先
	raw := strings.TrimSpace(a.SettingGet("cdn_trusted_cidrs", ""))
	if raw != "" {
		for _, cidr := range strings.Split(raw, ",") {
			cidr = strings.TrimSpace(cidr)
			if cidr == "" {
				continue
			}
			if IPInCIDR(ip, cidr) {
				return true
			}
		}
		return false
	}
	// 未配置时，cloudflare 模式用内置 CF 网段
	if mode == "cloudflare" {
		for _, cidr := range cdnCloudflareCIDRs() {
			if IPInCIDR(ip, cidr) {
				return true
			}
		}
	}
	return false
}

// isPrivateAddr 是否为内网地址（RFC1918 / 回环 / 链路本地）
//
// 与 urlguard.go 的 isPrivateIP 同口径，但入参是字符串，供 IP 解析路径使用。
func isPrivateAddr(ip string) bool {
	if ip == "" {
		return false
	}
	parsed := net.ParseIP(ip)
	if parsed == nil {
		return false
	}
	return isPrivateIP(parsed)
}
