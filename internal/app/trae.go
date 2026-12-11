// Trae 反代协议（protocol=trae）。
//
// 上游是 Trae 客户端私有协议，不是 OpenAI /chat/completions：
//
//	POST {gateway}/api/agent/v3/llm_utils_chat
//	Authorization: Cloud-IDE-JWT <token>  +  x-ide-token: <token>
//	请求体 {app_id, app_version_code, function, model, config_name, messages, stream:true, ...}
//
//	选模型靠**顶层 config_name**（不是 model_name）：只发 model_name 时上游
//	静默忽略它、落到该 function 的默认管线；两者并存会回 4023。2026-12-11 实测。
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
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"io"
	"strings"
)

func randRead(b []byte) (int, error) { return io.ReadFull(rand.Reader, b) }

func hexEncode(b []byte) string { return hex.EncodeToString(b) }

// Trae 必需字段；缺任一即视为不可用凭据
var traeRequiredFields = []string{"token", "gateway", "appId"}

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
	// 存量凭据补 userId（2026-12-01）：扫码登录时代一直没写这个字段，
	// 已经落库的账号不该因为我们的 bug 全部重新扫码。JWT 里本来就有，
	// 解析时补一次即可；已有值不动。
	if strings.TrimSpace(strOf(j, "userId")) == "" {
		if uid := TraeUserIDFromToken(strOf(j, "token")); uid != "" {
			j["userId"] = uid
		}
	}
	// 存量凭据升级构建号（2026-12-01）：20250819 是我们自己写进默认凭据表的
	// 假版本号，上游会因此把客户端判成过旧、降级到 gemini-2.5-flash 兜底
	// （详见 trae_identity.go 的 traeDefaultVersionCode）。用户上传的凭据若带
	// 真实构建号则不动——只把我们自己写进去的那个假值换掉。
	if intOf(j, "appVersionCode") == traeLegacyVersionCode {
		j["appVersionCode"] = traeDefaultVersionCode
	}
	return j
}

// traeCredentialExpired 凭据是否已过期（无过期信息视为未过期，交由上游判定）
//
// 2026-12-11 修正：原先只看 expiresAtMs，而历史凭据里根本没有这个字段
// （旧代码读的 ExpiredAt 上游不返回）——于是「已经过期」的账号在本地永远
// 判定为「未过期」，只能等上游回 401 才发现。现在退一步读 JWT 里的 exp。
func traeCredentialExpired(cred map[string]any) bool {
	ms := traeCredExpiryMs(cred)
	return ms > 0 && ms < nowMs()
}

// TraeCredentialError 校验凭据可用性，返回可展示的中文错误（空串=可用）
//
// 2026-12-11 纠正：旧版这里写「官方不提供自动续期」。那是旧契约时代的
// 结论——官方 ExchangeToken 续期一直可用，实测生产 4 个过期账号全部换新
// 成功（见 trae_refresh.go）。现在过期只在「没有 refreshToken」时才算
// 死路，其余情况由 TraeResolveCredential 先续期再判定。
func TraeCredentialError(cred map[string]any) string {
	if traeCredentialExpired(cred) {
		if strings.TrimSpace(strOf(cred, "refreshToken")) == "" {
			return "Trae token 已过期，且凭据里没有 refreshToken 可供续期：" +
				"请在桌面端 Trae 重新登录，重新导出/上传 storage.json"
		}
		return "Trae token 已过期（自动续期失败）：请检查账号是否被风控，或重新扫码登录"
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

// traeEffortLevel 本站四档 → Trae 线上档位；nil 表示不设置
//
// ## 本站对外的四档（2026-12-11 需求）
//
//	off  关闭思考
//	low  低级思考
//	high 中级思考
//	max  最大思考
//
// Trae 只认三个线上值：light / high / extra_high，**没有"关闭"**。
// 实测（账号 766，deepseek-v4.1-flash，各 6 次采样，中位 reasoning_tokens）：
//
//	基线（什么都不发）        90
//	reasoning_effort=none    132
//	custom level=none         88
//	enable_thinking=false     96
//	thinking.type=disabled    —— 同样无差异
//
// 四组与基线都没有显著差异，且不认识的档位值不报错（静默忽略）。
// **结论：这条链路关不掉思考**，所以 off 映射到最低档 light 而不是
// 假装"已关闭"——发一个上游不认的 "none" 只会让用户以为关掉了、
// 实际照旧思考，那正是本项目 thinking_render.go 铁律 1 明确禁止的静默降级。
//
// 注意 low 与 max 的区分靠的是 light / extra_high：light 是上游公布的最低档，
// extra_high 是最高档。medium 档在本站四档里没有独立位置，归到 high
// （四档设计里 "high" 就是中级思考）。
func traeEffortLevel(effort string) *string {
	e := strings.ToLower(strings.TrimSpace(effort))
	if e == "" {
		return nil
	}
	m := map[string]string{
		// 本站四档
		"off": "light", "low": "light", "high": "high", "max": "extra_high",
		// 线上值直通（客户端可能已经用了上游词表）
		"light": "light", "extra_high": "extra_high",
		// 各家方言归一
		"none": "light", "minimal": "light", "min": "light", "minimum": "light",
		"medium": "high", "mid": "high", "normal": "high", "standard": "high",
		"xhigh": "extra_high", "maximum": "extra_high", "high_plus": "extra_high",
	}
	if v, ok := m[e]; ok {
		return &v
	}
	return nil
}

// TraeUserIDFromToken 从 JWT 的 data.id 取用户标识
//
// ## 为什么必须补这一步（2026-12-01 实测）
//
// 扫码登录的换 token 接口**不返回 userId**（Result 里只有 Token / RefreshToken），
// 于是凭据里的 userId 一直是空串。实测 7 个账号：只有「上传 storage.json」
// 那一个有 userId，扫码登录的 6 个全空。
//
// userId 为空不只是显示问题：上游靠它认账号，认不出来就拿不到该账号下的
// 模型目录，于是 deepseek-v4-flash 这类模型根本不可见，请求被兜底到
// solo_agent 槽位，而那个槽位没有聊天模型，最终由 gemini-2.5-flash 应答——
// 表现就是「Trae 明显变呆、像网页聊天、不思考」。
//
// JWT 的 payload 里本来就有：data.id 就是用户标识（实测
// 763 号上传账号 data.id=1945470076989146，与凭据里的 userId 完全一致）。
// 所以不需要任何额外接口，解一次 base64 即可。
//
// 只在凭据里没有 userId 时使用，已有值一律不动（上传凭据的 userId 是
// 官方客户端写的，比我们解出来的更权威）。
func TraeUserIDFromToken(token string) string {
	parts := strings.Split(strings.TrimSpace(token), ".")
	if len(parts) < 2 {
		return ""
	}
	raw, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return ""
	}
	var claims map[string]any
	if json.Unmarshal(raw, &claims) != nil {
		return ""
	}
	data, ok := claims["data"].(map[string]any)
	if !ok {
		return ""
	}
	return strings.TrimSpace(strOf(data, "id"))
}
