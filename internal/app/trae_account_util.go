// 本文件承接 trae_account.go 的纯工具部分（无网络、无 App 状态）。
//
// 抽出来的原因：基址归一、域名白名单、数值归一、错误构造这四件小事
// 被签到业务引用，但和签到流程本身没有语义关系；
// 混在一起会让「签到怎么签」被工具函数打断。
package app

import (
	"net/url"
	"strings"
)

// TraeAccountBase 账号网关基址（对齐 PHP trae_account_base）
func TraeAccountBase(cred map[string]any) string {
	base := strings.TrimSpace(strOf(cred, "accountBase"))
	base = strings.TrimRight(base, "/")
	if base == "" {
		base = "https://api.trae.cn"
	}
	return base
}

// TraeGatewayAllowed 账号网关域名白名单（对齐 PHP trae_gateway_allowed）
//
// 安全策略：拒绝非官方域名的凭据，防止凭据被重定向到攻击者服务器。
// 复用 TraeChatEndpoint 的同一份白名单（traeAllowedGateways），
// 保证 CN / 国际版两个区域都能用，又不会放过第三方域名。
func TraeGatewayAllowed(rawURL string) bool {
	u, err := url.Parse(rawURL)
	if err != nil {
		return false
	}
	return traeHostAllowed(u.Hostname())
}

// TraeNum 数值归一（对齐 PHP trae_num）
//
// 只接受有限且非负的数值；字符串数字也接受；非法返回 nil。
func TraeNum(v any) *float64 {
	f, ok := toFloat(v)
	if !ok || f != f || f < 0 { // NaN 检查
		return nil
	}
	return &f
}

// errString 构造简单错误（局部用）
func errString(s string) error { return &simpleErr{s} }

type simpleErr struct{ s string }

func (e *simpleErr) Error() string { return e.s }
