// Trae 反代协议（protocol=trae）。
//
// 上游是 Trae 客户端私有协议，不是 OpenAI /chat/completions：
//
//	POST {gateway}/api/agent/v3/llm_utils_chat
//	Authorization: Cloud-IDE-JWT <token>  +  x-ide-token: <token>
//	请求体 {app_id, app_version_code, function, model_name, messages, stream:true, ...}
//
// 响应恒为 HTTP 200 + SSE 事件流（event: output / token_usage / error / done）。
//
// 对齐 PHP common/trae-{upstream,auth,messages,effort}.php。以下每条都来自实测：
//   - assistant.tool_calls 内字段名必须是 function_call（OpenAI 的 function 会让上游报
//     "ToolCall read field 4 'FunctionCall' error: required field Name is not set"）
//   - messages[].content 必须是内容块数组，字符串会被 400
//   - assistant 的 reasoning_content 上游不认，须剔除
//   - tools[].function.parameters 必须是 JSON 字符串（对象会被 400）
//   - custom_model.config_source 必须是数字 1（字符串会被静默降级）
//   - 档位只认 light / high / extra_high，其它值静默忽略（不报错只是没效果）
//   - token 是 JWT，过期后**不能自动续期**，必须回桌面端重新登录
package app

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/url"
	"strings"
)

func randRead(b []byte) (int, error) { return io.ReadFull(rand.Reader, b) }

func hexEncode(b []byte) string { return hex.EncodeToString(b) }

// Trae 必需字段；缺任一即视为不可用凭据
var traeRequiredFields = []string{"token", "gateway", "appId"}

// Trae 允许的网关主机（防被篡改的凭据把网关指向内网）
var traeAllowedGateways = []string{
	"trae-api-cn.mchost.guru",    // CN 个人版推理网关（chat + 倍率注册表）
	"api.trae.cn",                // CN 账号网关（额度/积分/签到/模型列表）
	"solo.trae.cn",               // CN remote 平面（dsh-connect-trae 的 REGION_GATEWAYS.cn.remote）
	"coresg-normal.trae.ai",      // 国际版推理网关（REGION_GATEWAYS.ai.chat / .remote）
	"growsg-normal.trae.ai",      // 国际版账号网关（REGION_GATEWAYS.ai.pay）
	"console.enterprise.trae.cn", // CN 企业版推理网关（tob_online 租户计费池）
}

// traeEnterpriseHost 企业版推理网关主机
//
// 这是**同一份凭据上的第二个推理网关**，不是第二个区域：模型目录、凭据、
// 协议都与 CN 个人版相同，只是请求发到这里时计费走企业池而非个人额度。
// 依据 dsh-connect-trae 的实测注释（2026-10-17，真实 toB 租户账号）：
// 同一模型从该主机调用不消耗个人 consumed_amount，而发往
// trae-api-cn.mchost.guru 会扣个人额度。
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

// TraeParseCredential 解析凭据 JSON
func TraeParseCredential(plain string) map[string]any {
	var j map[string]any
	if err := json.Unmarshal([]byte(strings.TrimSpace(plain)), &j); err != nil {
		return nil
	}
	for _, f := range traeRequiredFields {
		if strings.TrimSpace(strOf(j, f)) == "" {
			return nil
		}
	}
	return j
}

// traeCredentialExpired 凭据是否已过期（无 exp 视为未过期，交由上游判定）
func traeCredentialExpired(cred map[string]any) bool {
	ms := int64(intOf(cred, "expiresAtMs"))
	if ms <= 0 {
		// 兼容 float 形态
		ms = int64(floatOf(cred, "expiresAtMs"))
	}
	return ms > 0 && ms < nowMs()
}

// TraeCredentialError 校验凭据可用性，返回可展示的中文错误（空串=可用）
func TraeCredentialError(cred map[string]any) string {
	if traeCredentialExpired(cred) {
		return "Trae token 已过期（JWT exp 已过），且官方不提供自动续期：请" +
			"在桌面端 Trae 重新登录，重新导出/上传 storage.json"
	}
	return ""
}

// traeDeviceID 该账号发往上游的 x-device-id（一台设备一个账号）
//
// 不用凭据里原样的 deviceId：多个账号常从同一台桌面机导出，实测两个账号的
// deviceId 完全相同（3845421931986395），上游看到的就是「一台设备反复换号」。
//
// accountKey 可选：传了就用它查设备覆盖档，没传则退回 userId。
//
// 为什么必须支持 accountKey（2026-11-27 修正）：站内多数 Trae 凭据的
// userId 是空的，而覆盖档是按 account_key 存的。只用 userId 查会让覆盖档
// **永远读不到**——表现为「后台改了设备号，实际发出去的还是凭据里那个」，
// 以及「签到换号写回后不生效」。
func (a *App) traeDeviceID(cred map[string]any, accountKey ...string) string {
	key := strings.TrimSpace(strOf(cred, "userId"))
	if len(accountKey) > 0 && strings.TrimSpace(accountKey[0]) != "" {
		key = strings.TrimSpace(accountKey[0])
	}
	// relayDeviceTrae 见 relay_device.go
	if d := a.relayDeviceTrae(key); d != "" {
		return d
	}
	return strings.TrimSpace(strOf(cred, "deviceId"))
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

// TraeChatEndpoint 推理端点（gateway 来自凭据，经主机白名单校验）
func TraeChatEndpoint(cred map[string]any) (string, error) {
	g := strings.TrimRight(strings.TrimSpace(strOf(cred, "gateway")), "/")
	if !traeGatewayAllowed(g) {
		return "", fmt.Errorf("Trae 凭据里的 gateway 不是官方域名，已拒绝（安全策略）")
	}
	return g + "/api/agent/v3/llm_utils_chat", nil
}

// traeEffortLevel 通用档位 → Trae 线上档位；nil 表示不设置
func traeEffortLevel(effort string) *string {
	e := strings.ToLower(strings.TrimSpace(effort))
	if e == "" {
		return nil
	}
	m := map[string]string{
		"light": "light", "high": "high", "extra_high": "extra_high",
		"minimal": "light", "low": "light", "medium": "high",
		"xhigh": "extra_high", "max": "extra_high", "high_plus": "extra_high",
	}
	if v, ok := m[e]; ok {
		return &v
	}
	return nil
}
