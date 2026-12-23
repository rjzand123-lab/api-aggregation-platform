// Trae 客户端身份常量（appId / 构建号 / 默认槽位）。
package app

// traeDefaultAppID 官方 CN 客户端 product.json 的 appId；覆盖项见 traeAppIDFor。
const traeDefaultAppID = "6eefa01c-1036-4c7e-9ca5-d891f63bfcd8"

// traeDefaultVersionCode 官方客户端 product.json 的 buildId，不是 traeVersionCode。
const traeDefaultVersionCode = 1259727052546

// traeLegacyVersionCode 旧假版本号，解析存量凭据时升级为 traeDefaultVersionCode。
const traeLegacyVersionCode = 20250819

// 花名册版本号（2026-12-23 对齐 dsh-connect-trae 4.19.25/26 的实测）：
// 上游按 x-app-version-code 决定返回哪些模型——CN/企业池发 20261124 能多看到
// deepseek-v4.1-flash-1214 等 31 个模型；国际版尚无对照实测，继续用 20260716。
// 这两个值不是 buildId（product.json 的 buildId 不能决定名册）。
const (
	traeRosterVersionCodeCN = 20261124
	traeRosterVersionCodeSG = 20260716
)

// traeDefaultFunction 默认聊天 function：官方插件对齐为 solo_work_lite。
const traeDefaultFunction = "solo_work_lite"

// traeChatFunctionFallbacks 聊天槽位候选，顺序对齐官方 TRAE_CHANNEL_PRIORITY。
var traeChatFunctionFallbacks = []string{"solo_work_remote", "solo_work_lite", "solo_agent_remote", "chat_v3", "solo_coder"}
