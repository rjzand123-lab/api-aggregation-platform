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
	"encoding/json"
	"log"
	"net/http"
	"strings"
	"time"

	"aiapigo/internal/app"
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
	{"trae", "Trae（字节 Trae CN）",
		"字节 Trae 桌面客户端通道（私有 agent 协议）：凭据为 storage.json 解密后的最小字段集（token/gateway/appId）。JWT 过期后不能自动续期，须回桌面端重新登录",
		"https://trae-api-cn.mchost.guru/api/agent/v3/llm_utils_chat",
		"上传 Trae 的 storage.json（或粘贴解密后的凭据 JSON：token / gateway / appId / userId / expiresAtMs）",
		"upload_file", "trae",
		[]string{"auth", "upstream", "stream", "stream-util", "aggregate", "catalog", "rate", "account", "models", "vscdb", "vault", "vault-const", "vault-parse"}},
}

// adminRelay 反代渠道路由入口
func (s *Server) adminRelay(w http.ResponseWriter, r *http.Request, route string, sess *session) {
	switch route {
	case "wb_protocols":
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

	case "wb_fetch_models":
		// 取凭据（source_id 查库 或 内联 credential）
		cred, plain, msg := s.relayCredential(r)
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

	case "wb_credits":
		// 先解析 body：relayCredential 会消费请求体，之后再读就拿不到 source_id 了
		var body map[string]any
		if msg := decodeBodyInto(r, &body); msg != "" {
			apiErr(w, msg, 400)
			return
		}
		plain := strings.TrimSpace(strOf(body, "credential"))
		sid := appInt(body, "source_id")
		if plain == "" {
			if sid <= 0 {
				apiErr(w, "缺少凭据：请提供 credential（凭据 JSON）或 source_id（已保存的源）", 400)
				return
			}
			// 已保存的源：按 account_key 定位具体账号，否则退回第一把密钥
			keys := s.App.SourceKeysEnabled(sid)
			want := strings.TrimSpace(strOf(body, "account_key"))
			for _, k := range keys {
				p := s.App.KeyDecrypt(strOf(k, "key_value"))
				if p == "" {
					continue
				}
				if want == "" || app.RelayAccountKey("workbuddy", p) == want {
					plain = p
					break
				}
			}
			if plain == "" {
				apiErr(w, "该源没有可用的上游凭据", 400)
				return
			}
		}
		res := s.App.WorkBuddyFetchCredits(plain)
		if !res.OK {
			apiErr(w, "查询积分失败："+res.Error, 400)
			return
		}
		// 返回账号标识与套餐明细，并把结果写进 relay_account_state：
		// 不写库的话，弹窗关掉再打开积分就是空的（前端只改了内存）。
		acctKey := app.RelayAccountKey("workbuddy", plain)
		totalCap := 0.0
		for _, acc := range res.Accounts {
			if v, ok := acc["capacity"].(float64); ok {
				totalCap += v
			}
		}
		// source_id 可能没有（弹窗里尚未保存的新源）：有则写库，没有就只返回结果
		if sid > 0 && acctKey != "" {
			fields := map[string]any{
				"protocol":       "workbuddy",
				"credits_at":     time.Now().Unix(),
				"credits_error":  "",
				"credits_remain": res.Total,
			}
			if totalCap > 0 {
				fields["credits_total"] = totalCap
			}
			// 套餐明细一并落库：否则关掉弹窗再打开，「查积分」只剩合计数字
			if len(res.Accounts) > 0 {
				if b, jerr := json.Marshal(res.Accounts); jerr == nil {
					fields["credits_packages"] = string(b)
				}
			}
			if e := s.App.RelayStateUpsert(sid, acctKey, fields); e != nil {
				log.Printf("wb_credits: 保存积分失败 source=%d key=%s: %v", sid, acctKey, e)
			}
		}
		apiOK(w, map[string]any{
			"total":    res.Total,
			"accounts": res.Accounts,
			// packages 与统一路由（relay_credits_refresh）同名同构，
			// 前端只需认一套字段名，不必按路由分支
			"packages":    res.Accounts,
			"account_key": acctKey,
		})

	case "wb_checkin":
		_, plain, msg := s.relayCredential(r)
		if msg != "" {
			apiErr(w, msg, 400)
			return
		}
		res := s.App.WorkBuddyCheckin(plain)
		if !res.OK {
			apiErr(w, res.Message, 400)
			return
		}
		apiOK(w, map[string]any{"message": res.Message, "status": res.Status})

	case "wb_login_start":
		var body map[string]any
		if msg := decodeBodyInto(r, &body); msg != "" {
			apiErr(w, msg, 400)
			return
		}
		region := strOf(body, "region")
		if region != "global" {
			region = "cn"
		}
		data, errMsg := s.App.WorkBuddyLoginStart(region)
		if errMsg != "" {
			apiErr(w, "发起登录失败："+errMsg, 400)
			return
		}
		apiOK(w, data)

	case "wb_login_poll":
		var body map[string]any
		if msg := decodeBodyInto(r, &body); msg != "" {
			apiErr(w, msg, 400)
			return
		}
		state := strings.TrimSpace(strOf(body, "state"))
		if state == "" {
			apiErr(w, "缺少 state", 400)
			return
		}
		region := strOf(body, "region")
		if region != "global" {
			region = "cn"
		}
		res := s.App.WorkBuddyLoginPoll(state, region)
		switch strOf(res, "status") {
		case "ready":
			cred, _ := res["credential"].(*app.WorkBuddyCred)
			if cred == nil {
				apiErr(w, "登录失败：凭据解析异常", 400)
				return
			}
			// 只回传登录必需信息 + 凭据 JSON，不回显 token 片段
			apiOK(w, map[string]any{
				"status":      "ready",
				"nickname":    strOf(res, "nickname"),
				"uid":         cred.UID,
				"domain":      cred.Domain,
				"has_refresh": cred.RefreshToken != "",
				"credential":  app.WorkBuddySerializeCredential(cred),
			})
		case "waiting":
			apiOK(w, map[string]any{"status": "waiting"})
		default:
			apiErr(w, "登录失败："+strOf(res, "error"), 400)
		}

	case "wb_probe_effort":
		// 先解析 body（relayCredential 会读取请求体，这里必须先取出来，
		// 否则 body 被消费后第二次读不到 model 字段）
		var body map[string]any
		if msg := decodeBodyInto(r, &body); msg != "" {
			apiErr(w, msg, 400)
			return
		}
		model := strings.TrimSpace(strOf(body, "model"))
		if model == "" {
			apiErr(w, "缺少模型名", 400)
			return
		}
		// 凭据来源：内联 credential 或 source_id（与 PHP wb_cred_from_request 一致）
		var plain string
		if c := strings.TrimSpace(strOf(body, "credential")); c != "" {
			plain = c
		} else if sid := appInt(body, "source_id"); sid > 0 {
			row, err := s.App.DB.QueryRow(
				"SELECT key_value FROM source_keys WHERE source_id = ? AND enabled = 1 ORDER BY id ASC LIMIT 1", sid)
			if err != nil || row == nil {
				apiErr(w, "该源没有可用的上游凭据", 400)
				return
			}
			plain = s.App.KeyDecrypt(strOf(row, "key_value"))
			if plain == "" {
				apiErr(w, "凭据解密失败（.keys/enc.key 不可用或数据损坏）", 400)
				return
			}
		} else {
			apiErr(w, "缺少凭据：请提供 credential（凭据 JSON）或 source_id（已保存的源）", 400)
			return
		}
		cred := app.WorkBuddyParseCredential(plain)
		if cred == nil {
			apiErr(w, "凭据无法解析，请重新登录或粘贴凭据 JSON", 400)
			return
		}
		res := s.App.WorkBuddyProbeEffort(cred, model)
		apiOK(w, res)

	case "trae_probe":
		_, plain, msg := s.relayCredential(r)
		if msg != "" {
			apiErr(w, msg, 400)
			return
		}
		cred := app.TraeParseCredential(plain)
		if cred == nil {
			apiErr(w, "Trae 凭据不完整：需要 token / gateway / appId", 400)
			return
		}
		if e := app.TraeCredentialError(cred); e != "" {
			apiErr(w, e, 400)
			return
		}
		res := s.App.TraeProbeModels(cred)
		if !res.OK {
			apiErr(w, "获取模型失败："+res.Error, 400)
			return
		}
		apiOK(w, map[string]any{"models": res.Models, "url": res.URL})

	case "trae_credits":
		_, plain, msg := s.relayCredential(r)
		if msg != "" {
			apiErr(w, msg, 400)
			return
		}
		cred := app.TraeParseCredential(plain)
		if cred == nil {
			apiErr(w, "Trae 凭据不完整", 400)
			return
		}
		res := s.App.TraeFetchCredits(cred)
		if !res.OK {
			apiErr(w, "查询积分失败："+res.Error, 400)
			return
		}
		// 字段对齐 PHP api/admin-routes/trae.php 的 trae_credits 返回
		apiOK(w, map[string]any{
			"total":            res.Total,
			"consumed":         res.Consumed,
			"remain":           res.Remain,
			"ratio":            res.Ratio,
			"isCreditsBilling": res.IsCreditsBilling,
			"unlimited":        false,
			"message":          res.Message,
		})

	case "trae_checkin":
		_, plain, msg := s.relayCredential(r)
		if msg != "" {
			apiErr(w, msg, 400)
			return
		}
		cred := app.TraeParseCredential(plain)
		if cred == nil {
			apiErr(w, "Trae 凭据不完整", 400)
			return
		}
		res := s.App.TraeCheckin(cred)
		if !res.OK {
			apiErr(w, res.Message, 400)
			return
		}
		apiOK(w, map[string]any{"message": res.Message})

	case "trae_rates":
		_, plain, msg := s.relayCredential(r)
		if msg != "" {
			apiErr(w, msg, 400)
			return
		}
		cred := app.TraeParseCredential(plain)
		if cred == nil {
			apiErr(w, "Trae 凭据不完整", 400)
			return
		}
		res := s.App.TraeFetchRatesMap(cred, app.TraeCatalogFunctions(cred))
		if len(res.Map) == 0 {
			msg := res.Error
			if msg == "" {
				msg = "倍率注册表没有返回任何模型"
			}
			apiErr(w, msg, 400)
			return
		}
		// 字段对齐 PHP api/admin-routes/trae-billing.php 的 trae_rates
		apiOK(w, map[string]any{
			"count":   len(res.Map),
			"rates":   res.Map,
			"url":     res.URL,
			"message": "已获取 " + itoa(len(res.Map)) + " 个模型的倍率（×0 表示当前免费，越低越便宜）",
		})

	default:
		apiErr(w, "该反代路由尚未迁移到 Go 实现: "+route, 503)
	}
}

// relayCredentialWithKey 同 relayCredential，但额外返回 source_keys.id
//
// gemini-cli / qwen-code / qoder 等需要续期的渠道要把新 token 回写到对应密钥行，
// 只有 keyID 存在时才能写；内联凭据（尚未保存）keyID 为 0。
func (s *Server) relayCredentialWithKey(r *http.Request) (plain string, keyID int, errMsg string) {
	body, err := decodeJSONBody(r)
	if err != nil {
		return "", 0, "请求体必须是合法的 JSON"
	}
	if c := strings.TrimSpace(strOf(body, "credential")); c != "" {
		return c, 0, ""
	}
	sid := appInt(body, "source_id")
	if sid <= 0 {
		return "", 0, "缺少凭据：请提供 credential（凭据 JSON）或 source_id（已保存的源）"
	}
	row, err := s.App.DB.QueryRow(
		"SELECT id, key_value FROM source_keys WHERE source_id = ? AND enabled = 1 ORDER BY id ASC LIMIT 1", sid)
	if err != nil || row == nil {
		return "", 0, "该源没有可用的上游凭据"
	}
	p := s.App.KeyDecrypt(strOf(row, "key_value"))
	if p == "" {
		return "", 0, "凭据解密失败（.keys/enc.key 不可用或数据损坏）"
	}
	return p, intOfAny(row, "id"), ""
}

// relayCredential 解析请求里的凭据
//
// 两种来源（与 PHP wb_cred_from_request 一致）：
//   - source_id：已保存的源 → 查库解密（编辑既有源的场景）
//   - credential：内联凭据 JSON（新增源、尚未保存的场景）
//
// 两者都没有时明确报错，不猜。
func (s *Server) relayCredential(r *http.Request) (cred map[string]any, plain string, errMsg string) {
	body, err := decodeJSONBody(r)
	if err != nil {
		return nil, "", "请求体必须是合法的 JSON"
	}
	// 内联凭据优先（新增源场景）
	if c := strings.TrimSpace(strOf(body, "credential")); c != "" {
		return nil, c, ""
	}
	// 已保存源：取第一个密钥解密
	sid := appInt(body, "source_id")
	if sid <= 0 {
		return nil, "", "缺少凭据：请提供 credential（凭据 JSON）或 source_id（已保存的源）"
	}
	row, err := s.App.DB.QueryRow(
		"SELECT key_value FROM source_keys WHERE source_id = ? AND enabled = 1 ORDER BY id ASC LIMIT 1", sid)
	if err != nil || row == nil {
		return nil, "", "该源没有可用的上游凭据"
	}
	p := s.App.KeyDecrypt(strOf(row, "key_value"))
	if p == "" {
		return nil, "", "凭据解密失败（.keys/enc.key 不可用或数据损坏）"
	}
	return nil, p, ""
}
