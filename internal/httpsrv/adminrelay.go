// 管理端反代渠道路由（WorkBuddy / Trae）。
//
// 对齐 PHP api/admin-routes/workbuddy.php + trae.php + trae-billing.php。
//
// 安全约束：
//   - 全部路由要求管理员会话 + CSRF（写操作）
//   - 凭据只在内存里流转，任何返回体都不回显 accessToken/refreshToken
//   - 档位实测与签到是花钱/改状态的操作，必须 POST
package httpsrv

import (
	"net/http"
)

// relayProtocolMeta 反代协议元数据（与 PHP relay_protocols() 一致）
type relayProtocolMeta struct {
	ID         string
	Name       string
	Note       string
	DefaultURL string
	Credential string
	// AuthKind 认证方式（前端映射中文，见 admin-relay-probe-render.js 的 AUTH 表）
	AuthKind string
	// FilePrefix 实现文件前缀（Go 与 PHP 同一命名规则；qwen-code/gemini-cli 与 id 不同）
	FilePrefix string
	// Expected 该协议应存在的实现文件后缀（用于协议自检的「缺失」判定）
	Expected []string
}


// relayProtocols 全部反代协议（顺序与 PHP 一致，前端下拉框按此顺序渲染）
var relayProtocols = []relayProtocolMeta{
	{"workbuddy", "WorkBuddy",
		"腾讯 CodeBuddy / WorkBuddy 客户端通道，凭据为登录态 JSON（含 accessToken / refreshToken），支持自动续期",
		"https://copilot.tencent.com/v2/chat/completions",
		"粘贴 WorkBuddy 凭据 JSON（accessToken / refreshToken / uid / domain / expiresAtMs）",
		"qr", "workbuddy",
		[]string{"auth", "refresh", "catalog", "upstream", "login", "billing", "probe-effort"}},
	{"qoder", "Qoder（阿里 Qoder CN）",
		"阿里 Qoder CN 官方客户端通道（COSY 签名 + Encode=1），凭据由管理员 PAT 登录生成，token 过期自动续期",
		"https://gateway.qoder.com.cn/algo/api/v2/service/pro/sse/agent_chat_generation?FetchKeys=llm_model_result&AgentId=agent_common&Encode=1",
		"粘贴 Qoder 凭据 JSON（token / refreshToken / uid / machineId / expiresAtMs），可用「PAT 登录」一键生成",
		"pat", "qoder",
		[]string{"auth", "token", "catalog", "upstream", "sign", "stream"}},
	{"qwen-code", "Qwen Code（阿里通义 CLI）",
		"阿里通义 Qwen Code CLI 通道（设备码认证）。⚠ 当前服务器出口 IP 被上游 WAF 拦截、官方免费额度已停，暂不可用",
		"https://dashscope.aliyuncs.com/compatible-mode/v1/chat/completions",
		"粘贴 Qwen Code 凭据 JSON（accessToken / refreshToken / expiresAtMs），可用「设备码登录」一键生成",
		"device_code", "qwencode",
		[]string{"auth", "token", "catalog", "upstream", "device"}},
	{"iflow", "iFlow（心流）",
		"心流 OpenAI 兼容通道，API Key 直填（无需 OAuth）；固定模型目录，glm-*/deepseek-r1 的 thinking 参数待实测",
		"https://apis.iflow.cn/v1/chat/completions",
		"粘贴 iFlow API Key（可直接填裸 Key，或 {\"apiKey\":\"...\",\"expiresAtMs\":0}）",
		"api_key", "iflow",
		[]string{"auth", "catalog", "upstream"}},
	{"kiro", "Kiro（AWS Kiro IDE / Amazon Q Developer）",
		"AWS SSO OIDC 设备码登录（Builder ID），上游是私有 JSON + AWS Event Stream 二进制帧；凭据含 profileArn，过期自动续期",
		"https://codewhisperer.us-east-1.amazonaws.com/generateAssistantResponse",
		"粘贴 Kiro 凭据 JSON（clientId / clientSecret / accessToken / refreshToken / expiresAtMs / profileArn / region），可用「设备码登录」一键生成",
		"device_code", "kiro",
		[]string{"auth", "token", "catalog", "upstream", "device", "eventstream", "messages", "profile", "stream"}},
	{"gemini-cli", "Gemini CLI（Google Code Assist）",
		"Google Gemini CLI 客户端通道：OAuth 回环回调在用户桌面，服务端只能粘贴 oauth_creds.json；项目号由 loadCodeAssist 自动发现并缓存，access_token 过期自动续期",
		"https://cloudcode-pa.googleapis.com/v1internal:generateContent",
		"粘贴 ~/.gemini/oauth_creds.json 的内容（access_token / refresh_token / expiry_date / scope / token_type，可附加 project_id）",
		"creds_json", "geminicli",
		[]string{"auth", "token", "catalog", "upstream", "messages", "project", "response", "stream", "tools"}},
	{"doubao", "豆包（Doubao 网页版）",
		"字节豆包网页会话通道：凭据为扫码登录后的浏览器 Cookie（无需 a_bogus 签名）。上游是私有 JSON + 字节跳动三行帧（非标准 SSE），只支持文本输入；模型由菜单 model_item_key 指定，工作任务模型走会员额度",
		"https://www.doubao.com/chat/completion",
		`粘贴豆包网页的完整 Cookie 头（必需 sessionid / sessionid_ss / sid_tt / uid_tt），或 {"cookie":"...","userAgent":"...","referer":"...","secChUa":"...","query":{...}} JSON`,
		"cookie", "doubao",
		[]string{"cookie", "body-prompt", "body-model", "body-option", "frame", "block", "stream", "normalize", "pipe"}},
	{"trae", "Trae（字节 Trae CN）",
		"字节 Trae 桌面客户端通道（私有 agent 协议）：凭据为 storage.json 解密后的最小字段集（token/gateway/appId）。JWT 过期后不能自动续期，须回桌面端重新登录",
		"https://trae-api-cn.mchost.guru/api/agent/v3/llm_utils_chat",
		"上传 Trae 的 storage.json（或粘贴解密后的凭据 JSON：token / gateway / appId / userId / expiresAtMs）",
		"upload_file", "trae",
		[]string{"auth", "upstream", "stream", "stream-util", "aggregate", "catalog", "rate", "account", "models", "vscdb", "vault", "vault-const", "vault-parse"}},
}


func (s *Server) adminRelay(w http.ResponseWriter, r *http.Request, route string, sess *session) {
	switch route {
	case "wb_protocols":
		s.adminRelayWbProtocols(w, r)
	case "wb_fetch_models":
		s.adminRelayWbFetchModels(w, r)
	case "wb_credits":
		s.adminRelayWbCredits(w, r)
	case "wb_checkin":
		s.adminRelayWbCheckin(w, r)
	case "wb_login_start":
		s.adminRelayWbLoginStart(w, r)
	case "wb_login_poll":
		s.adminRelayWbLoginPoll(w, r)
	case "wb_probe_effort":
		s.adminRelayWbProbeEffort(w, r)
	case "trae_probe":
		s.adminRelayTraeProbe(w, r)
	case "trae_test_account":
		s.adminRelayTestAccount(w, r)
	case "trae_credits":
		s.adminRelayTraeCredits(w, r)
	case "trae_checkin":
		s.adminRelayTraeCheckin(w, r)
	case "trae_rates":
		s.adminRelayTraeRates(w, r)
	case "trae_login_start":
		s.adminTraeLoginStart(w, r)
	case "trae_login_poll":
		s.adminTraeLoginPoll(w, r)
	case "trae_login_complete":
		s.adminTraeLoginComplete(w, r)
	default:
		apiErr(w, "该反代路由尚未迁移到 Go 实现: "+route, 503)
	}
}

// adminRelayWbProtocols wb_protocols 路由分支（从 adminRelay 拆出）
func (s *Server) adminRelayWbProtocols(w http.ResponseWriter, r *http.Request, ownerUID ...int) {
	out := make([]map[string]any, 0, len(relayProtocols))
	for _, p := range relayProtocols {
		out = append(out, map[string]any{
			"id":          p.ID,
			"name":        p.Name,
			"note":        p.Note,
			"default_url": p.DefaultURL,
			"credential":  p.Credential,
		})
	}
	apiOK(w, map[string]any{"protocols": out})
}

// adminRelayWbFetchModels wb_fetch_models 路由分支（从 adminRelay 拆出）
func (s *Server) adminRelayWbFetchModels(w http.ResponseWriter, r *http.Request, ownerUID ...int) {
	// 取凭据（source_id 查库 或 内联 credential）
	cred, plain, msg := s.relayCredential(r, ownerUID...)
	if msg != "" {
		apiErr(w, msg, 400)
		return
	}
	_ = cred
	// 返回结构化模型（id/name/multiplier/vision）：前端 mergeFromApi
	// 读的是这些键，只回 id 字符串数组会渲染成一片空行
	items, url, errMsg := s.App.WorkBuddyProbeModelsRich(plain)
	if errMsg != "" {
		apiErr(w, errMsg, 400)
		return
	}
	apiOK(w, map[string]any{"models": items, "url": url})
}
