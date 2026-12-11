// 请求来源 IP 的三值快照（2026-12-11 需求：请求 IP 要能看出「有没有套代理」）。
//
// 为什么需要它（与 clientip.go 的分工）：
//
//	clientip.go  回答「这次请求的**最终认定** IP 是谁」，供限速/审计使用；
//	本文件      回答「这个认定是怎么来的、客户端自己声明了什么」，
//	            只用于留痕与人工判断，**绝不参与限速或权限判定**。
//
// 三值口径：
//
//	Final     最终认定 IP（= ResolveClientIP 的结果，限速键就用它）
//	Direct    直连来源 IP（r.RemoteAddr 规范化；生产是 frpc/nginx 的地址）
//	Forwarded 代理头声明的原始值（X-Forwarded-For / CF-Connecting-IP，截断保存）
//
// 为什么必须把三者分开记：
//
//	只看最终 IP 时，「某人套了一层代理」和「某人真的从那个 IP 来」在日志里
//	一模一样。分开记之后，管理员能一眼看出「Final 与 Forwarded 最左一跳不一致」
//	——那说明客户端**自带**了 X-Forwarded-For（正常用户不会发这个头），
//	是换 IP 绕过限速的典型特征。
//
// 边界（必须遵守）：ProxySuspected 只是提示，**不得**据此拒绝请求或改限速键。
// 判错会误伤正常用户，而真正的防线是 clientip.go 的「来源网段受信才采信头」。
package app

import (
	"context"
	"net/http"
	"strings"
)

// IPInfo 一次请求的来源 IP 快照（字段长度与 request_logs 的列宽一致）
type IPInfo struct {
	Final     string // 最终认定 IP
	Direct    string // 直连来源 IP
	Forwarded string // 代理头原始声明（已截断）
	Via       string // 认定方式：direct / x-real-ip / frp-xff / cloudflare / cdn-header
}

// ipForwardedMaxLen request_logs.client_ip_forwarded 的列宽（varchar 255）
//
// 截断在**字节边界**上做会切坏 UTF-8（虽然 IP 头理论上只有 ASCII，
// 但这是外部输入，不能假设）。所以按 rune 截断，与项目其它文案列同口径。
const ipForwardedMaxLen = 255

// ipInfoCtxKey 请求上下文里 IPInfo 的键（空结构体，避免与其它包的键碰撞）
type ipInfoCtxKey struct{}

// WithIPInfo 把 IP 快照放进请求上下文
//
// 调用点：HTTP 层的数据面入口（httpsrv/server_part2.go 的 handleV1）。
// 为什么走 context 而不是加函数参数：LogRequest 在 app 包内、由多条
// 输出路径（流式/非流式/失败/Anthropic）分别调用，逐个加参数会牵动
// 十余处签名；而 context 从 handler 一路带到 failover，FailoverResult
// 在构造时把它取出来即可（见 failover_part2.go）。
func WithIPInfo(ctx context.Context, info IPInfo) context.Context {
	return context.WithValue(ctx, ipInfoCtxKey{}, info)
}

// IPInfoFrom 从上下文取 IP 快照；没有则返回零值（老调用点/后台测试日志）
func IPInfoFrom(ctx context.Context) IPInfo {
	if ctx == nil {
		return IPInfo{}
	}
	if v, ok := ctx.Value(ipInfoCtxKey{}).(IPInfo); ok {
		return v
	}
	return IPInfo{}
}

// ResolveIPInfo 生成一次请求的 IP 快照
//
// Final 直接复用 ResolveClientIP（**唯一**真实 IP 判定实现），本函数只负责
// 记录「直连地址」「代理头原文」和「认定方式」，不重写任何信任判断。
func ResolveIPInfo(headers http.Header, fallback string, a *App) IPInfo {
	info := IPInfo{
		Direct: IPNormalize(fallback),
		Final:  ResolveClientIP(headers, fallback, a, nil),
	}
	if info.Final == "" {
		info.Final = info.Direct
	}
	info.Forwarded = TruncRunes(ipForwardedRaw(headers, a), ipForwardedMaxLen)
	info.Via = ipViaOf(info, headers, a)
	return info
}

// ipForwardedRaw 取「客户端/代理声明的地址」原始头值
//
// 顺序与 ResolveClientIP 的采信顺序一致（CF 优先，其次 XFF），
// 这样 Forwarded 与 Final 的对比才有意义：若两者最左一跳不同，
// 说明客户端在链路上自己塞过值。
func ipForwardedRaw(headers http.Header, a *App) string {
	if headers == nil {
		return ""
	}
	mode := "off"
	if a != nil {
		mode = strings.ToLower(strings.TrimSpace(a.SettingGet("cdn_mode", "off")))
	}
	if mode == "cloudflare" {
		if cf := strings.TrimSpace(headers.Get("CF-Connecting-IP")); cf != "" {
			return cf
		}
	}
	return strings.TrimSpace(headers.Get("X-Forwarded-For"))
}

// ipViaOf 判定「最终 IP 是从哪儿来的」（仅供展示，不参与任何逻辑）
func ipViaOf(info IPInfo, headers http.Header, a *App) string {
	switch {
	case info.Final == "":
		return "unknown"
	case info.Direct == "" || info.Final == info.Direct:
		return "direct"
	}
	// 直连地址是本机/内网：说明前面还有我们自己的 frpc/nginx 一跳
	if isLoopbackAddr(info.Direct) || isPrivateAddr(info.Direct) {
		if headers != nil {
			if rip := IPNormalize(headers.Get("X-Real-IP")); rip != "" && rip == info.Final {
				return "x-real-ip"
			}
		}
		return "frp-xff"
	}
	mode := "off"
	if a != nil {
		mode = strings.ToLower(strings.TrimSpace(a.SettingGet("cdn_mode", "off")))
	}
	if mode == "cloudflare" && headers != nil {
		if cf := IPNormalize(headers.Get("CF-Connecting-IP")); cf != "" && cf == info.Final {
			return "cloudflare"
		}
	}
	return "cdn-header"
}

// ProxySuspected 客户端是否自己塞了代理头（疑似用代理/伪造 IP）
//
// 判据：代理头最左一跳与最终认定 IP 不一致。
//
//	正常用户：不发 X-Forwarded-For → 头里只有我们自己的链路写入的值，
//	          最左一跳就是最终 IP；
//	套代理/伪造：头里最左是客户端自己写的值，与我们认定的 IP 不同。
//
// **只是提示**：调用方不得据此拒绝请求或改限速键（见文件头）。
func (i IPInfo) ProxySuspected() bool {
	if i.Forwarded == "" {
		return false
	}
	first := ""
	for _, part := range strings.Split(i.Forwarded, ",") {
		if ip := IPNormalize(part); ip != "" {
			first = ip
			break
		}
	}
	return first != "" && i.Final != "" && first != i.Final
}
