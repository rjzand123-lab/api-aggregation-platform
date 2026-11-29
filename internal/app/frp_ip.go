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
	// 从右往左跳过「本机/内网」的跳（nginx 与 frpc 追加的都是它们），
	// 第一个非内网的合法地址就是真实客户端。
	for i := len(parts) - 1; i >= 0; i-- {
		ip := IPNormalize(parts[i])
		if ip == "" {
			continue
		}
		if ip == remote || isPrivateAddr(ip) || isLoopbackAddr(ip) {
			continue // 我们自己这一侧追加的，继续往左找
		}
		return ip
	}
	return ""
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
