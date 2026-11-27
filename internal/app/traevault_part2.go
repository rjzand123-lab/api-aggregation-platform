// 本文件由 traevault.go 按职责拆分而来（原文件超 200 行硬上限）。
package app

import (
	"encoding/base64"
	"encoding/json"
	"net/url"
	"strings"
	"time"
)

// traeDefaultCredential 网关所需的最小凭据
//
// appId 的取值（2026-11-26 修正）：原先硬编码 "6e6f6b6d6a6b6f6e"（ASCII 解码
// 就是 "nokmjkon"），从最早的 Go 重构版本继承下来，早已被上游废弃——
// 实测对任何模型、任何 function 都返回：
//
//	event:error data:{"code":2001,"message":"failed to get TCC config for appId=...: record not found"}
//
// 换成现役 Trae CN IDE 的 bootConfig.hub.appId（UUID 形状）后立刻打通。
// 这个值来自 DSH 插件 dsh-workbuddy-trae-qoder-connect 的实测常量，
// 与推理端点 /api/agent/v3/llm_utils_chat 配套。
//
// 做成可配置（settings.trae_app_id）：厂商换 appId 时不用改代码重发布。
func traeDefaultCredential() map[string]any {
	return map[string]any{
		"product":        "cn",
		"gateway":        "https://trae-api-cn.mchost.guru",
		"accountBase":    "https://api.trae.cn",
		"appId":          traeDefaultAppID,
		"appVersionCode": 20250819,
		"function":       traeDefaultFunction,
	}
}

// traeAccountBaseForGateway 按推理网关推导账号网关（CN / 国际版两个区域）
//
// 缺省值只覆盖 CN。上传 storage.json 得到的凭据若指向国际版推理网关
// （coresg-normal.trae.ai），账号网关也必须跟着换，否则积分/签到/模型目录全 404。
// 无法识别时返回空串（调用方保留已有值或走缺省）。
func traeAccountBaseForGateway(gateway string) string {
	host := ""
	if u, err := url.Parse(strings.TrimSpace(gateway)); err == nil {
		host = strings.ToLower(u.Hostname())
	}
	switch {
	case host == "":
		return ""
	case host == "coresg-normal.trae.ai" || strings.HasSuffix(host, ".coresg-normal.trae.ai"):
		return "https://growsg-normal.trae.ai" // REGION_GATEWAYS.ai.pay
	case strings.HasSuffix(host, "trae.ai"):
		return "https://growsg-normal.trae.ai"
	}
	return "https://api.trae.cn"
}

// TraeVaultParse 解析 Trae 凭据内容（对应 PHP trae_parse_credential）
func TraeVaultParse(raw string) TraeVaultParseResult {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return TraeVaultParseResult{Error: "内容为空：请上传 storage.json 或粘贴凭据 JSON"}
	}
	if len(raw) > 8*1024*1024 {
		return TraeVaultParseResult{Error: "文件过大（上限 8MB）"}
	}

	var session map[string]any
	deviceID := ""
	source := ""

	// 情况 C：已导出/手工粘贴的明文凭据快照
	var doc map[string]any
	if json.Unmarshal([]byte(raw), &doc) == nil {
		if tok, _ := doc["token"].(string); tok != "" {
			session = doc
			deviceID, _ = doc["deviceId"].(string)
			source = "credential.json"
		}
	}
	if session == nil {
		ex := traeExtractSession(raw)
		if ex == nil {
			return TraeVaultParseResult{
				Error: "未找到可用的 Trae 登录态：请上传桌面端的 storage.json（含 iCubeAuthInfo 条目），或粘贴已导出的 credential.json",
			}
		}
		session = ex.Session
		deviceID = ex.DeviceID
		source = ex.Source
	}

	token := strings.TrimSpace(strOf(session, "token"))
	if token == "" {
		return TraeVaultParseResult{Error: "解密结果里没有 token（该账号可能未登录）"}
	}

	d := traeDefaultCredential()
	product := strOf(session, "product")
	if product == "" {
		product = "cn"
	}
	pick := func(key, def string) string {
		if v := strings.TrimSpace(strOf(session, key)); v != "" {
			return v
		}
		return def
	}
	gateway := pick("gateway", d["gateway"].(string))
	// 账号网关缺省值只覆盖 CN；若推理网关指向国际版，账号网关必须跟着换，
	// 否则积分/签到/模型目录会打到 CN 域名而全部 404。
	accountBaseDefault := traeAccountBaseForGateway(gateway)
	if accountBaseDefault == "" {
		accountBaseDefault = d["accountBase"].(string)
	}
	cred := map[string]any{
		"formatVersion":  2,
		"product":        product,
		"gateway":        gateway,
		"accountBase":    pick("accountBase", pick("host", accountBaseDefault)),
		"appId":          pick("appId", d["appId"].(string)),
		"appVersionCode": d["appVersionCode"],
		"function":       pick("defaultFunction", pick("function", d["function"].(string))),
		"token":          token,
	}
	if avc := intOf(session, "appVersionCode"); avc > 0 {
		cred["appVersionCode"] = avc
	}
	if deviceID != "" {
		cred["deviceId"] = deviceID
	}
	// 账号信息（只用于后台显示身份，便于区分多账号）
	if acc, ok := session["account"].(map[string]any); ok {
		if u := strOf(acc, "username"); u != "" {
			cred["username"] = u
		}
		if uid := strOf(acc, "userId"); uid != "" {
			cred["userId"] = uid
		}
	}
	if uid := strOf(session, "userId"); uid != "" {
		if _, ok := cred["userId"]; !ok {
			cred["userId"] = uid
		}
	}

	exp := TraeJWTExp(token)
	now := time.Now().Unix()
	return TraeVaultParseResult{
		OK:         true,
		Credential: cred,
		Source:     source,
		UserID:     strOf(cred, "userId"),
		Username:   strOf(cred, "username"),
		ExpiredAt:  exp,
		Expired:    exp > 0 && exp < now,
		DeviceID:   deviceID,
	}
}

// TraeJWTExp JWT payload 的 exp（秒）；非法/无 exp 返回 0
func TraeJWTExp(token string) int64 {
	parts := strings.Split(token, ".")
	if len(parts) < 2 {
		return 0
	}
	seg := strings.NewReplacer("-", "+", "_", "/").Replace(parts[1])
	// 补齐 base64 padding
	if pad := len(seg) % 4; pad != 0 {
		seg += strings.Repeat("=", 4-pad)
	}
	b, err := base64.StdEncoding.DecodeString(seg)
	if err != nil {
		return 0
	}
	var j map[string]any
	if json.Unmarshal(b, &j) != nil {
		return 0
	}
	if exp, ok := j["exp"]; ok {
		if f, ok := toFloat(exp); ok {
			return int64(f)
		}
	}
	return 0
}

// traeDefaultAppID 现役 Trae CN IDE 的产品级 App 身份
//
// 取值来自官方客户端 product.json 的 bootConfig.hub.appId（与 agent.appId 同串），
// 实测依据见 DSH 插件 dsh-workbuddy-trae-qoder-connect 的 TRAE_PRODUCTS.cn。
//
// 历史踩坑（2026-11-26）：上一版是 "6e6f6b6d6a6b6f6e"（ASCII "nokmjkon"），
// 上游已注销该 appId 的 TCC 配置，任何请求都回 code 2001
// "failed to get TCC config for appId=...: record not found"，
// 表现为「HTTP 200 但没有任何内容产出」——很容易被误判成账号失效。
//
// 需要覆盖时改 settings.trae_app_id，见 traeAppIDFor。
const traeDefaultAppID = "6eefa01c-1036-4c7e-9ca5-d891f63bfcd8"

// traeDefaultFunction 默认槽位 —— **solo_agent**（2026-11-27 晚二次实测修正）
//
// ## 为什么从 chat_v3 改回 solo_agent
//
// 15:11 的提交 f59bdfe 把默认槽位从 solo_agent 改成 chat_v3，理由是
// solo_agent 会回 4011 限流。那次只验证了「响应里有 token 流」，
// **没验证「token 流的内容是不是真在干活」**。
//
// 18:40 用同一份真实请求（119 个工具定义 + 6 条消息、末尾是注入的时间上下文）
// 直连上游做对照，结果完全相反：
//
//	solo_agent → 1.8s，event:output 返回 tool_calls(skill)，prompt_tokens=22116 ✅
//	chat_v3    → 11.6s，逐字复读最后一条 user 的注入文本，连发 20000 个 output
//	              事件、**不发 token_usage**，正文 9.8 万字全是重复内容 ❌
//
// chat_v3 连测三次全部复读，稳定复现。这不是限流（限流会回 4011 错误帧），
// 是上游把「最后一条 user 消息」当成待续写文本接着往下抄。
//
// 表现就是用户看到的：会话里模型回答变成一长串
// 「Elapsed since the preceding model-visible message: unavailable.」。
//
// ## 教训（写在这里防止再被改回去）
//
// 判定槽位可用**不能只看 HTTP 200 或「有 token 流」**。上游的失败方式有三种：
//
//	2001 / 4011 / 4001 → 有明确的 event:error 帧，容易发现
//	复读注入文本        → 200 + 正常 SSE + 大量 output 事件，**最容易误判为成功**
//
// 第二种只能靠看正文内容识别，见 trae_echo.go。
//
// ## 实测矩阵（2026-11-27，CN 个人版网关 + 本项目真实请求形态）
//
//	solo_work_remote   → 2001 no function config found（该 appId 未开通）
//	solo_work_lite     → 2001 no function config found（同上）
//	solo_agent_remote  → 4011 限流
//	solo_agent         → ✅ 正常 token 流，含 tool_calls
//	chat_v3            → ❌ 复读最后一条 user（2026-11-27 18:40 起实测）
//	solo_coder         → 4011 限流
//
// 换账号/换套餐后要重新跑一遍上面的矩阵，**并且检查正文是否在复读**。
//
// ## 为什么不用官方 dsh-connect-trae 的优先级
//
// 官方插件（v4.19.2）把 CN 排成
// solo_work_remote → solo_work_lite → solo_agent_remote → chat_v3 → solo_coder。
// 那是**面向有 Remote/SOLO 套餐的账号**测出来的，我们这批凭据前三个全是 2001。
// 以本账号的实测结果为准。
const traeDefaultFunction = "solo_agent"

// traeChatFunctionFallbacks 可尝试的聊天槽位，按本账号实测可用性排序
//
// **顺序即优先级**，第一个可用的胜出。solo_agent 排首位（实测唯一正常）；
// chat_v3 保留在列表里，便于换账号/上游修复后直接切换验证。
var traeChatFunctionFallbacks = []string{"solo_agent", "chat_v3"}

// traeIsChatCallableFunction 该槽位是否属于「可发聊天请求」的候选
//
// 用于把凭据里可能存在的历史值（solo_agent / default 等）挡在外面：
// 它们要么被限流、要么未开通，一律改写成 traeDefaultFunction。
func traeIsChatCallableFunction(fn string) bool {
	for _, f := range traeChatFunctionFallbacks {
		if f == fn {
			return true
		}
	}
	return false
}

// traeAppIDFor 取本次请求要用的 appId
//
// 优先级：设置项 trae_app_id → 凭据里上传的 appId → 内置默认值。
//
// 为什么设置项优先：凭据是从客户端导出的，里面的 appId 可能是导出时那一刻的值；
// 而设置项是管理员显式指定的，厂商换 appId 时改一处即可全站生效，
// 不必让所有账号重新上传凭据。
func traeAppIDFor(a *App, cred map[string]any) string {
	if v := strings.TrimSpace(a.SettingGet("trae_app_id", "")); v != "" {
		return v
	}
	if cred != nil {
		if v := strings.TrimSpace(strOf(cred, "appId")); v != "" && v != "6e6f6b6d6a6b6f6e" {
			return v
		}
	}
	return traeDefaultAppID
}
