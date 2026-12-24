// 管理端反代渠道路由（WorkBuddy / Trae）。
// 详细决策记录已移入知识库与提交说明。
package httpsrv

import (
	"aiapigo/internal/app"
	"encoding/json"
	"log"
	"net/http"
	"strings"
	"time"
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

// relayProtocols 可**新增**的反代协议元数据（前端下拉框按此顺序渲染）
// 详细决策记录已移入知识库与提交说明。
var relayProtocols = []relayProtocolMeta{
	{"workbuddy", "WorkBuddy",
		"腾讯 CodeBuddy / WorkBuddy 客户端通道，凭据为登录态 JSON（含 accessToken / refreshToken），支持自动续期",
		"https://copilot.tencent.com/v2/chat/completions",
		"粘贴 WorkBuddy 凭据 JSON（accessToken / refreshToken / uid / domain / expiresAtMs）",
		"qr", "workbuddy",
		[]string{"auth", "refresh", "catalog", "upstream", "login", "billing", "probe-effort"}},
	{"doubao", "豆包（Doubao 网页版）",
		"字节豆包网页会话通道：凭据为扫码登录后的浏览器 Cookie（无需 a_bogus 签名）。上游是私有 JSON + 字节跳动三行帧（非标准 SSE），只支持文本输入；模型由菜单 model_item_key 指定，工作任务模型走会员额度",
		"https://www.doubao.com/chat/completion",
		`粘贴豆包网页的完整 Cookie 头（必需 sessionid / sessionid_ss / sid_tt / uid_tt），或 {"cookie":"...","userAgent":"...","referer":"...","secChUa":"...","query":{...}} JSON`,
		"cookie", "doubao",
		[]string{"cookie", "body-prompt", "body-model", "body-option", "frame", "block", "stream", "normalize", "pipe"}},
	{"qoder", "Qoder（阿里 Qoder CN）",
		"阿里 Qoder 客户端通道（COSY 签名 + Encode=1 报文）：凭据为 PAT 交换或网页授权得到的 jobToken JSON，支持自动续期",
		"https://gateway.qoder.com.cn/algo/api/v2/service/pro/sse/agent_chat_generation?FetchKeys=llm_model_result&AgentId=agent_common&Encode=1",
		"粘贴 Qoder 凭据 JSON（token / refreshToken / uid / machineId / pat / region），或直接填 pt- 开头的 PAT 登录",
		"pat", "qoder",
		[]string{"codec", "endpoint", "credential", "wire", "build", "stream", "queue", "models", "account", "oauth", "media", "toolindex"}},
	{"trae", "Trae（字节 Trae CN）",
		"字节 Trae 桌面客户端通道（私有 agent 协议）：凭据为 storage.json 解密后的最小字段集（token/gateway/appId）。JWT 过期后可自动续期",
		"https://api5-normal.mchost.guru/api/agent/v3/create_agent_task",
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
	case "wb_benefits":
		s.adminRelayWbBenefits(w, r)
	case "wb_benefit_claim":
		s.adminRelayWbBenefitClaim(w, r)
	case "wb_draw_image":
		s.adminRelayWbDrawImage(w, r)
	case "wb_video_submit":
		s.adminRelayWbVideoSubmit(w, r)
	case "wb_video_poll":
		s.adminRelayWbVideoPoll(w, r)
	case "wb_web_search":
		s.adminRelayWbWebSearch(w, r)
	case "wb_login_start":
		s.adminRelayWbLoginStart(w, r)
	case "wb_login_poll":
		s.adminRelayWbLoginPoll(w, r)
	case "wb_probe_effort":
		s.adminRelayWbProbeEffort(w, r)
	case "wb_model_tps":
		s.adminRelayWbModelTps(w, r)
	case "wb_model_probe":
		s.adminRelayWbModelProbe(w, r)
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
	case "trae_draw_image":
		s.adminRelayTraeDrawImage(w, r)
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
		apiErr(w, relayProbeUserMsg(ownerUID, errMsg), 400)
		return
	}
	apiOK(w, map[string]any{"models": items, "url": url})
}

// ---- 合并自 adminrelay_part2.go ----

// 本文件由 adminrelay.go 按职责拆分而来（原文件超 200 行硬上限）。

// adminRelayWbCredits wb_credits 路由分支（从 adminRelay 拆出）
func (s *Server) adminRelayWbCredits(w http.ResponseWriter, r *http.Request, ownerUID ...int) {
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
		apiErr(w, relayProbeUserMsg(ownerUID, "查询积分失败："+res.Error), 400)
		return
	}
	// 返回账号标识与套餐明细，并把结果写进 relay_account_state：
	// 不写库的话，弹窗关掉再打开积分就是空的（前端只改了内存）。
	acctKey := app.RelayAccountKey("workbuddy", plain)
	totalCap := 0.0
	for _, acc := range res.Accounts {
		if v, ok := acc["capacity"].(float64); ok && strOf(acc, "unit") == "credits" {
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
		"total":           res.Total,
		"remain":          res.Total,
		"resource_points": res.ResourceTotal,
		"accounts":        res.Accounts,
		// packages 与统一路由（relay_credits_refresh）同名同构，
		// 前端只需认一套字段名，不必按路由分支
		"packages":    res.Accounts,
		"account_key": acctKey,
	})
}

// adminRelayWbCheckin wb_checkin 路由分支（从 adminRelay 拆出）
func (s *Server) adminRelayWbCheckin(w http.ResponseWriter, r *http.Request, ownerUID ...int) {
	_, plain, msg := s.relayCredential(r, ownerUID...)
	if msg != "" {
		apiErr(w, msg, 400)
		return
	}
	res := s.App.WorkBuddyCheckin(plain)
	if !res.OK {
		apiErr(w, relayProbeUserMsg(ownerUID, res.Message), 400)
		return
	}
	apiOK(w, map[string]any{"message": relayProbeUserMsg(ownerUID, res.Message), "status": res.Status})
}

// adminRelayWbLoginStart wb_login_start 路由分支（从 adminRelay 拆出）
func (s *Server) adminRelayWbLoginStart(w http.ResponseWriter, r *http.Request) {
	s.adminRelayWbLoginStartForOwner(w, r, 0)
}

// adminRelayWbLoginStartForOwner 发起 WorkBuddy 登录（用户端失败文案脱敏）。
func (s *Server) adminRelayWbLoginStartForOwner(w http.ResponseWriter, r *http.Request, ownerUID int) {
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
		msg := "发起登录失败：" + errMsg
		if ownerUID > 0 {
			msg = "发起登录失败，请稍后重试"
		}
		apiErr(w, msg, 400)
		return
	}
	apiOK(w, data)
}

// adminRelayWbLoginPoll wb_login_poll 路由分支（从 adminRelay 拆出）
func (s *Server) adminRelayWbLoginPoll(w http.ResponseWriter, r *http.Request) {
	s.adminRelayWbLoginPollForOwner(w, r, 0)
}

// adminRelayWbLoginPollForOwner 轮询 WorkBuddy 登录（用户端失败文案脱敏）。
func (s *Server) adminRelayWbLoginPollForOwner(w http.ResponseWriter, r *http.Request, ownerUID int) {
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
		msg := "登录失败：" + strOf(res, "error")
		if ownerUID > 0 {
			msg = "登录失败，请重新发起"
		}
		apiErr(w, msg, 400)
	}
}

// ---- 合并自 adminrelay_part3.go ----

// 本文件由 adminrelay.go 按职责拆分而来（原文件超 200 行硬上限）。

// adminRelayWbProbeEffort wb_probe_effort 路由分支（从 adminRelay 拆出）
// ownerUID 可选：用户端调用时传入当前用户 ID，用于校验 source_id 归属
func (s *Server) adminRelayWbProbeEffort(w http.ResponseWriter, r *http.Request, ownerUID ...int) {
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
		// 2026-12-19 审查修复：用户端必须校验源归属，不能凭任意 source_id 解密他人凭据
		if uid := uidOf(ownerUID); uid > 0 {
			if _, ok := s.relaySourceFor(sid, uid); !ok {
				apiErr(w, "渠道不存在或无权操作", 400)
				return
			}
		}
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
	apiOK(w, relayProbeUserResult(ownerUID, res))
}

// adminRelayTraeProbe trae_probe 路由分支（从 adminRelay 拆出）
func (s *Server) adminRelayTraeProbe(w http.ResponseWriter, r *http.Request, ownerUID ...int) {
	plain, keyID, msg := s.relayCredentialWithKey(r, ownerUID...)
	if msg != "" {
		apiErr(w, msg, 400)
		return
	}
	// 走 Resolve：过期凭据先续期再执行（2026-12-11）。后台「查积分/签到/
	// 测试模型」是最常用的人工入口，用 Parse 会让过期账号每次都报错。
	cred := s.App.TraeResolveCredential(plain, keyID)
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
		apiErr(w, relayProbeUserMsg(ownerUID, "获取模型失败："+res.Error), 400)
		return
	}
	apiOK(w, map[string]any{"models": res.Models, "url": res.URL})
}

// adminRelayTraeCredits trae_credits 路由分支（从 adminRelay 拆出）
func (s *Server) adminRelayTraeCredits(w http.ResponseWriter, r *http.Request, ownerUID ...int) {
	plain, keyID, msg := s.relayCredentialWithKey(r, ownerUID...)
	if msg != "" {
		apiErr(w, msg, 400)
		return
	}
	// 走 Resolve：过期凭据先续期再执行（2026-12-11）。后台「查积分/签到/
	// 测试模型」是最常用的人工入口，用 Parse 会让过期账号每次都报错。
	cred := s.App.TraeResolveCredential(plain, keyID)
	if cred == nil {
		apiErr(w, "Trae 凭据不完整", 400)
		return
	}
	res := s.App.TraeFetchCredits(cred)
	if !res.OK {
		apiErr(w, relayProbeUserMsg(ownerUID, "查询积分失败："+res.Error), 400)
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
}

// adminRelayTraeCheckin trae_checkin 路由分支（从 adminRelay 拆出）
func (s *Server) adminRelayTraeCheckin(w http.ResponseWriter, r *http.Request, ownerUID ...int) {
	plain, keyID, msg := s.relayCredentialWithKey(r, ownerUID...)
	if msg != "" {
		apiErr(w, msg, 400)
		return
	}
	// 走 Resolve：过期凭据先续期再执行（2026-12-11）。后台「查积分/签到/
	// 测试模型」是最常用的人工入口，用 Parse 会让过期账号每次都报错。
	cred := s.App.TraeResolveCredential(plain, keyID)
	if cred == nil {
		apiErr(w, "Trae 凭据不完整", 400)
		return
	}
	res := s.App.TraeCheckin(cred)
	if !res.OK {
		apiErr(w, relayProbeUserMsg(ownerUID, res.Message), 400)
		return
	}
	apiOK(w, map[string]any{"message": relayProbeUserMsg(ownerUID, res.Message)})
}

// adminRelayTraeRates trae_rates 路由分支（从 adminRelay 拆出）
func (s *Server) adminRelayTraeRates(w http.ResponseWriter, r *http.Request, ownerUID ...int) {
	plain, keyID, msg := s.relayCredentialWithKey(r, ownerUID...)
	if msg != "" {
		apiErr(w, msg, 400)
		return
	}
	// 走 Resolve：过期凭据先续期再执行（2026-12-11）。后台「查积分/签到/
	// 测试模型」是最常用的人工入口，用 Parse 会让过期账号每次都报错。
	cred := s.App.TraeResolveCredential(plain, keyID)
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
		apiErr(w, relayProbeUserMsg(ownerUID, msg), 400)
		return
	}
	// 字段对齐 PHP api/admin-routes/trae-billing.php 的 trae_rates
	apiOK(w, map[string]any{
		"count":   len(res.Map),
		"rates":   res.Map,
		"url":     res.URL,
		"message": "已获取 " + app.Itoa(len(res.Map)) + " 个模型的倍率（×0 表示当前免费，越低越便宜）",
	})
}

// ---- 合并自 adminrelay_part4.go ----

// 本文件由 adminrelay.go 按职责拆分而来（原文件超 200 行硬上限）。

// relayCredentialWithKey 同 relayCredential，但额外返回 source_keys.id
//
// gemini-cli / qwen-code 等需要续期的渠道要把新 token 回写到对应密钥行，
// 只有 keyID 存在时才能写；内联凭据（尚未保存）keyID 为 0。
func (s *Server) relayCredentialWithKey(r *http.Request, ownerUID ...int) (plain string, keyID int, errMsg string) {
	body, err := decodeJSONBody(r)
	if err != nil {
		return "", 0, "请求体必须是合法的 JSON"
	}
	return s.relayCredentialForBody(body, uidOf(ownerUID))
}

// relayCredentialForBody 从已解码的请求体取凭据（与 relayCredentialWithKey 同口径，
// 供需要同时读取 prompt 等其它字段的 handler 复用，避免请求体被二次消费）。
func (s *Server) relayCredentialForBody(body map[string]any, ownerUID int) (plain string, keyID int, errMsg string) {
	if c := strings.TrimSpace(strOf(body, "credential")); c != "" {
		return c, 0, ""
	}
	sid := appInt(body, "source_id")
	if sid <= 0 {
		return "", 0, "缺少凭据：请提供 credential（凭据 JSON）或 source_id（已保存的源）"
	}
	// 归属校验（越权关卡）：传 source_id 时本函数会**解密该源的上游凭据**，
	// 若不校验，用户端传别人的 source_id 就能拿到别人的账号凭据。
	// ownerUID 缺省 0 = 管理端（保持既有调用点行为不变）。
	if _, ok := s.relaySourceFor(sid, ownerUID); !ok {
		msg, _ := relayErrNotFound()
		return "", 0, msg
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
// 详细决策记录已移入知识库与提交说明。
func (s *Server) relayCredential(r *http.Request, ownerUID ...int) (cred map[string]any, plain string, errMsg string) {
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
	// 归属校验：同 relayCredentialWithKey，防止用户端读到别人的上游凭据
	if _, ok := s.relaySourceFor(sid, uidOf(ownerUID)); !ok {
		msg, _ := relayErrNotFound()
		return nil, "", msg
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

// uidOf 取可变 ownerUID 的第一个值（缺省 0 = 管理端）
// 详细决策记录已移入知识库与提交说明。
func uidOf(ownerUID []int) int {
	if len(ownerUID) > 0 {
		return ownerUID[0]
	}
	return 0
}
