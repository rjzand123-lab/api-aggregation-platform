// Trae 网关白名单与凭据主机判定（protocol=trae）：只做「凭据里的 gateway 能发到哪」。
// 白名单与端点必须同文件：改白名单而不看端点拼接，是最容易漏掉的安全改动。
package app

import (
	"net/url"
	"strings"
)

// Trae 允许的网关主机（防被篡改的凭据把网关指向内网）
var traeAllowedGateways = []string{
	"trae-api-cn.mchost.guru",    // CN 个人版推理网关（chat + 倍率注册表）
	"api.trae.cn",                // CN 账号网关（额度/积分/签到/模型列表）
	"solo.trae.cn",               // CN remote 平面（dsh-connect-trae 的 REGION_GATEWAYS.cn.remote）
	"coresg-normal.trae.ai",      // 国际版推理网关（REGION_GATEWAYS.ai.chat / .remote）
	"growsg-normal.trae.ai",      // 国际版账号网关（REGION_GATEWAYS.ai.pay）
	"console.enterprise.trae.cn", // CN 企业版推理网关（tob_online 租户计费池）
}

// traeEnterpriseHost 企业版推理网关主机：同一份凭据的第二个推理网关，计费走企业池。
const traeEnterpriseHost = "console.enterprise.trae.cn"

// traeIsEnterpriseGateway 凭据网关是否指向企业版
func traeIsEnterpriseGateway(gateway string) bool {
	u, err := url.Parse(strings.TrimSpace(gateway))
	if err != nil {
		return false
	}
	host := strings.ToLower(u.Hostname())
	return host == traeEnterpriseHost || strings.HasSuffix(host, "."+traeEnterpriseHost)
}

// traeGatewayAllowed 凭据里的网关是否落在允许主机清单内
func traeGatewayAllowed(rawURL string) bool {
	u, err := url.Parse(rawURL)
	if err != nil {
		return false
	}
	host := strings.ToLower(u.Hostname())
	if host == "" {
		return false
	}
	return traeHostAllowed(host)
}

// traeIsIntlCredential 凭据是否指向国际版（推理网关或账号网关在 trae.ai 域）
func traeIsIntlCredential(cred map[string]any) bool {
	for _, key := range []string{"gateway", "accountBase"} {
		u, err := url.Parse(strings.TrimSpace(strOf(cred, key)))
		if err != nil {
			continue
		}
		host := strings.ToLower(u.Hostname())
		if host == "trae.ai" || strings.HasSuffix(host, ".trae.ai") {
			return true
		}
	}
	return false
}

// traeHostAllowed 主机名是否在白名单内（已解析出的 host 直接判定）
func traeHostAllowed(host string) bool {
	host = strings.ToLower(strings.TrimSpace(host))
	if host == "" {
		return false
	}
	for _, ok := range traeAllowedGateways {
		if host == ok || strings.HasSuffix(host, "."+ok) {
			return true
		}
	}
	return false
}
