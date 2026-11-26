// 本文件承载 Trae 扫码登录的「区域端点契约」。
//
// 单独成文件的原因：扫码登录的区域差异不是参数差异，而是**三套不同端点**
// （授权页 + 换 token 基址/路径 + 写入凭据的网关），三者必须成套使用。
// 把它与登录流程（PKCE/轮询/凭据组装）分开，改端点时不必碰流程代码。
package app

import "strings"

// traeLoginRegion 扫码登录的区域/版本（决定授权页、换 token 端点与凭据网关）
//
// 三者的差异不是"可选优化"，而是**不同端点**，用错就换不到 token：
//   - cn：授权页 www.trae.cn，换 token api.trae.cn/trae/api/v3/...（实测 HTTP 400 参数错）
//   - ai：授权页 www.trae.ai，换 token growsg-normal.trae.ai/trae/api/v3/...
//     （实测 400 + 英文报错，证明端点真实存在；api.trae.ai 是 404，不是它）
//   - enterprise：授权页 console.enterprise.trae.cn，换 token 走**旧版**路径
//     /cloudide/api/v3/trae/oauth/ExchangeToken（实测该路径 200，新版路径 404）
//
// ClientID 按版本区分而非按区域（插件实测四版本各自只认自己的）：
// cn 与 ai 共用 DESKTOP_CLIENT_ID，SOLO 包才用另一个。这里三档都用桌面版。
type traeLoginRegion string

const (
	traeLoginRegionCN         traeLoginRegion = "cn"
	traeLoginRegionAI         traeLoginRegion = "ai"
	traeLoginRegionEnterprise traeLoginRegion = "enterprise"
)

// traeLoginEndpoint 一个区域的扫码端点契约
type traeLoginEndpoint struct {
	AuthHost     string // 授权页域名（拼 /authorization）
	ExchangeBase string // 换 token 的基址
	ExchangePath string // 换 token 的路径（企业版是旧版路径）
	Gateway      string // 写入凭据的推理网关
	AccountBase  string // 写入凭据的账号网关
}

// traeLoginEndpoints 各区域端点表
//
// 每一项的端点都经过实测（见 traeLoginRegion 注释）；企业版的换 token
// 契约未用真实租户账号跑通，只确认了路径存在，故在 UI 上单独标注。
var traeLoginEndpoints = map[traeLoginRegion]traeLoginEndpoint{
	traeLoginRegionCN: {
		AuthHost:     "https://www.trae.cn",
		ExchangeBase: "https://api.trae.cn",
		ExchangePath: "/trae/api/v3/oauth/ExchangeToken",
		Gateway:      "https://trae-api-cn.mchost.guru",
		AccountBase:  "https://api.trae.cn",
	},
	traeLoginRegionAI: {
		AuthHost:     "https://www.trae.ai",
		ExchangeBase: "https://growsg-normal.trae.ai",
		ExchangePath: "/trae/api/v3/oauth/ExchangeToken",
		Gateway:      "https://coresg-normal.trae.ai",
		AccountBase:  "https://growsg-normal.trae.ai",
	},
	traeLoginRegionEnterprise: {
		AuthHost:     "https://console.enterprise.trae.cn",
		ExchangeBase: "https://console.enterprise.trae.cn",
		// 企业版走旧版路径：新版 /trae/api/v3/... 在企业网关是 404
		ExchangePath: "/cloudide/api/v3/trae/oauth/ExchangeToken",
		Gateway:      "https://console.enterprise.trae.cn",
		AccountBase:  "https://api.trae.cn",
	},
}

// traeLoginEndpointOf 取区域端点；未知区域按 CN 处理
func traeLoginEndpointOf(region traeLoginRegion) traeLoginEndpoint {
	if ep, ok := traeLoginEndpoints[region]; ok {
		return ep
	}
	return traeLoginEndpoints[traeLoginRegionCN]
}

// TraeLoginRegionOf 把外部字符串（HTTP 入参 / 前端选项）归一为区域枚举
//
// 只认三个白名单值，其余一律落到 CN——避免任意字符串被当成区域拼进端点。
func TraeLoginRegionOf(raw string) traeLoginRegion {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "ai", "global", "intl", "international":
		return traeLoginRegionAI
	case "enterprise", "ent", "tob":
		return traeLoginRegionEnterprise
	default:
		return traeLoginRegionCN
	}
}
