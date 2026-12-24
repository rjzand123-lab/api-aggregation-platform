// Qoder 渠道端点与常量（protocol=qoder）。
//
// 行为对齐 dsh-provider-qoder 的端点表：global 走 qoder.sh 域、china 走
// qoder.com.cn 域；网关平面（对话/队列/模型目录/媒体）与 OpenAPI 平面
// （PAT 交换/刷新/userinfo/额度/计划）分别落在 baseUrl 与 openApiUrl。
package app

import "strings"

const (
	// QoderVersion 网关平面协议版本（与官方客户端 1.2.1 对齐）
	QoderVersion = "1.2.1"
	// QoderCosyVersion COSY 签名/对话请求版本（对齐 OFM qoder-cn 的 COSY_VERSION）
	QoderCosyVersion = "1.1.96-hotfix.8"
	// QoderLoginVersion 登录态版本头
	QoderLoginVersion = "v2"
	// QoderClientType 网关平面客户端类型（OFM qoder-cn app 客户端 = 10）
	QoderClientType = "10"
	// QoderMachineType 机器类型魔数（非对话请求固定 = 5）
	QoderMachineType = "5"
	// QoderChatTask 对话任务类型
	QoderChatTask = "FREE_INPUT"
	// QoderSessionType 会话类型（OFM app 客户端 = app）
	QoderSessionType = "app"
	// QoderBusinessProduct 对话业务产品标识（OFM app 客户端）
	QoderBusinessProduct = "app"
	// QoderScene 对话场景标识（OFM app 客户端）
	QoderScene = "app"
	// QoderAgentID 默认 agent id
	QoderAgentID = "agent_common"
	// QoderChatPath 对话路径（含固定 query）
	QoderChatPath = "/algo/api/v2/service/pro/sse/agent_chat_generation?FetchKeys=llm_model_result&AgentId=agent_common&Encode=1"
	// QoderModelListPath 模型目录路径
	QoderModelListPath = "/algo/api/v2/model/list?Encode=1"
	// QoderQueueStatusPath 排队状态查询路径
	QoderQueueStatusPath = "/algo/api/v2/service/ask/queue/status"
	// QoderQueueFinishPath 排队 lease 释放路径
	QoderQueueFinishPath = "/algo/api/v2/service/ask/finish?Encode=1"
	// QoderBusinessFinishPath 业务收尾路径
	QoderBusinessFinishPath = "/algo/api/v2/service/business/finish?Encode=1"
	// QoderWebSearchPath 联网搜索路径（center 平面）
	QoderWebSearchPath = "/api/v1/webSearch/oneSearch"
	// QoderImageUploadPath 图片上传路径（center 平面）
	QoderImageUploadPath = "/api/v2/image/upload"
	// QoderOpenAPIExchangePath PAT 交换 jobToken
	QoderOpenAPIExchangePath = "/api/v1/jobToken/exchange"
	// QoderOpenAPIRefreshPath jobToken 刷新
	QoderOpenAPIRefreshPath = "/api/v1/jobToken/refresh"
	// QoderOpenAPIUserInfoPath 用户信息（取 uid）
	QoderOpenAPIUserInfoPath = "/api/v1/userinfo"
	// QoderOpenAPIUsagePath 额度查询（App 账号侧，Bearer + ClientType 10）
	QoderOpenAPIUsagePath = "/sash/api/v2/me/usage"
	// QoderOpenAPILegacyUsagePath 旧额度查询（COSY 签名；主接口失败时兜底）
	QoderOpenAPILegacyUsagePath = "/api/v2/quota/usage"
	// QoderOpenAPIPlanPath 订阅计划
	QoderOpenAPIPlanPath = "/api/v2/user/plan"
	// QoderOpenAPIStatusPath 用户状态
	QoderOpenAPIStatusPath = "/api/v3/user/status"
	// QoderOpenAPIDevicePollPath 设备码登录轮询
	QoderOpenAPIDevicePollPath = "/api/v1/deviceToken/poll"
	// QoderOpenAPIDeviceRefreshPath 设备码 token 刷新
	QoderOpenAPIDeviceRefreshPath = "/api/v1/deviceToken/refresh"
	// QoderCenterPublicEndpointsPath 公有端点清单（center 平面）
	QoderCenterPublicEndpointsPath = "/jarv/api/v1/endpoints/public/encoded"
)

// qoderEndpoint 一个区域的三套域名
type qoderEndpoint struct {
	BaseURL   string // 网关平面
	OpenAPI   string // OpenAPI 平面
	CenterURL string // 中心平面（媒体/联网搜索）
}

var qoderEndpointsByRegion = map[string]qoderEndpoint{
	"china": {
		BaseURL:   "https://gateway.qoder.com.cn",
		OpenAPI:   "https://openapi.qoder.com.cn",
		CenterURL: "https://gateway.qoder.com.cn",
	},
	"global": {
		BaseURL:   "https://api3.qoder.sh",
		OpenAPI:   "https://openapi.qoder.sh",
		CenterURL: "https://center.qoder.sh",
	},
}

// NormalizeQoderRegion 归一区域：只认 china / global，空或未知默认 china
//
// 默认 china：站点主要用户是国内账号（登录与上游都是 .com.cn 域）。
func NormalizeQoderRegion(region string) string {
	switch strings.ToLower(strings.TrimSpace(region)) {
	case "global", "intl", "international", "overseas":
		return "global"
	}
	return "china"
}

// qoderEndpointFor 按区域取端点组
func qoderEndpointFor(region string) qoderEndpoint {
	if ep, ok := qoderEndpointsByRegion[NormalizeQoderRegion(region)]; ok {
		return ep
	}
	return qoderEndpointsByRegion["china"]
}

// qoderGatewayBase 网关平面基址
func qoderGatewayBase(region string) string { return qoderEndpointFor(region).BaseURL }

// qoderOpenAPIBase OpenAPI 平面基址
func qoderOpenAPIBase(region string) string { return qoderEndpointFor(region).OpenAPI }

// qoderCenterBase 中心平面基址
func qoderCenterBase(region string) string { return qoderEndpointFor(region).CenterURL }

// qoderChatURL 对话 URL
func qoderChatURL(region string) string { return qoderGatewayBase(region) + QoderChatPath }

// qoderModelListURL 模型目录 URL
func qoderModelListURL(region string) string { return qoderGatewayBase(region) + QoderModelListPath }

// qoderQueueStatusURL 排队状态查询 URL
func qoderQueueStatusURL(region, requestSetID, modelKey, queueType string) string {
	u := qoderGatewayBase(region) + QoderQueueStatusPath + "?requestSetId=" + urlQueryEscape(requestSetID) + "&modelKey=" + urlQueryEscape(modelKey)
	if queueType != "" {
		u += "&queueType=" + urlQueryEscape(queueType)
	}
	return u
}
