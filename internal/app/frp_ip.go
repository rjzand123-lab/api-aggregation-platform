// FRP 内网穿透下的真实客户端 IP 解析。
//
// 本项目的实际部署链路：
//
//	用户(公网) → frps(外网机 101.201.75.239:15443, vhostHTTPPort=18080)
//	           → frpc(本机 /usr/local/frpc/frpc.toml, type="http")
//	           → 127.0.0.1:92 nginx → 127.0.0.1:23188 Go
//
// 每一跳都会往 X-Forwarded-For 追加自己的来源地址，于是 Go 收到的 XFF 形如：
//
//	<客户端自带，可伪造>, <frps 写入的真实客户端 IP>, <nginx 写入的本机地址>
//
// 关键结论：**最左可伪造，最右是本机**，可信的是「从右往左第一个非内网地址」。
// 详见 frpClientIP 的注释。
package app

import (
	"net"
	"net/http"
	"strings"
)

// SettingFRPMode FRP 内网穿透模式开关（settings 键）
//
// 默认开启（"1"）：本项目生产就是 FRP 部署，关掉会让所有请求退化成
// 同一个内网 IP（实测日志里全是 192.168.2.4），按 IP 限速将完全失效。
// 若将来改成「nginx 直接监听公网」，可置 0 关闭推断。
const SettingFRPMode = "frp_mode"

// frpClientIP 从 FRP 链路中解析真实客户端 IP；不适用或不可信时返回空串
//
// ## 为什么不能直接取 XFF 的第一跳
//
// XFF 是**可追加**的列表，客户端可以自带任意值：
//
//	客户端自带:  X-Forwarded-For: 1.1.1.1        ← 伪造
//	frps 追加:   X-Forwarded-For: 1.1.1.1, 真实IP ← frps 写的是真的
//	nginx 追加:  X-Forwarded-For: 1.1.1.1, 真实IP, 127.0.0.1
//
// 最左是客户端伪造的，最右是本机 nginx 追加的（不是客户端）。**可信的是
// 「去掉末尾本机地址后剩下的最后一跳」**——那是 frps 写进去的权威值。
//
// ## 为什么这样不可伪造
//
// 只有 RemoteAddr 属于本机（回环/内网）时才走这条分支，说明请求必然经过
// 我们自己的 frpc/nginx。公网直连 23188 的 RemoteAddr 是公网地址，走不到这里。
// 攻击者即使伪造 XFF，他的伪造值会出现在**更左边**，被右移挤掉。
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

	// 从右往左，跳过「本机/内网」和「CDN 节点」，取第一个剩余的可信地址。
	//
	// 实测链路（2026-11-29，tcpdump 抓 tcp port 92 得到）：
	//
	//	用户 → 阿里云 ESA CDN(219.153.159.x) → frps(101.201.75.239)
	//	     → frpc(本机) → nginx:92 → Go:23188
	//
	// 抵达 nginx 的 XFF 形如：
	//
	//	<客户端伪造值>, <真实客户端IP>, <CDN 回源节点IP>
	//
	// 三条实测样本：
	//	101.91.110.164, 61.170.77.45
	//	27.115.124.70, 121.89.63.74
	//	240e:330:8a7b:5600:1eff:55cf:6cbd:7305, 219.153.159.34
	//
	// 为什么要跳过 CDN 节点（最右）：所有用户共用那一小批节点 IP，
	// 若取它做限速键，全站会退化成同一个键（任意用户超限锁住所有人）。
	//
	// 为什么不取最左：客户端可自带 XFF，实测伪造 "X-Forwarded-For: 1.2.3.4"
	// 后 nginx 收到 "1.2.3.4, <真实IP>, <CDN节点>" —— 伪造值排在最左。
	// 取最左等于把限速交给攻击者控制。
	//
	// 所以：**跳过所有「我们自己这一侧」的跳（本机/内网/CDN 节点），
	// 剩下最靠右的那个才是 frps 写入的真实客户端**。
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
		return ip
	}
	return ""
}

// isCDNNodeIP 该地址是否属于 CDN 回源节点（这些 IP 由众多用户共用）
//
// 判定依据（按可靠度排序）：
//  1. 显式配置的网段 cdn_trusted_cidrs（管理员最清楚自己的 CDN 出口）
//  2. cloudflare 模式下的内置 CF 网段
//  3. 配置的 cdn_mode=proxy 且未配网段时，退回「不跳过」（无法判断，不猜）
//
// 为什么不干脆把「所有非内网的倒数第二个」当答案：某些部署下 CDN 会追加
// 多跳，写死位置不可靠。用「按网段排除」更稳，且管理员可通过
// cdn_trusted_cidrs 精确控制。
func (a *App) isCDNNodeIP(ip string) bool {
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
