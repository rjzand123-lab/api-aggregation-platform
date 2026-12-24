// 反代渠道的专属管理员路由：Qoder / Qwen Code / Gemini CLI / iFlow。
// 详细决策记录已移入知识库与提交说明。
package httpsrv

import (
	"aiapigo/internal/app"
	"log"
	"net/http"
	"regexp"
	"strings"
)

// qwencodeDeviceCodeOK 设备码形状校验（上游是 base64url 风格的随机串）
var qwencodeDeviceCodeRe = regexp.MustCompile(`^[A-Za-z0-9_-]{16,200}$`)

// kiroDeviceCodeRe Kiro 设备码形状校验（AWS 返回的是不透明串，字符集放宽）
//
// 上限取 1000 而非 PHP 的 1024：Go 的 regexp 默认最大重复次数为 1000，
// 1024 会直接 panic。设备码实际长度远小于该值，语义等价。
var kiroDeviceCodeRe = regexp.MustCompile(`^[A-Za-z0-9._~+/=-]{8,1000}$`)

func (s *Server) adminRelayProviders(w http.ResponseWriter, r *http.Request, route string, sess *session) {
	switch route {
	case "qoder_pat_login":
		s.adminRelayProvidersQoderPatLogin(w, r)
	case "qoder_oauth_begin", "qoder_oauth_poll":
		s.adminRelayQoderOAuth(w, r, route)
	case "qoder_probe":
		s.adminRelayProvidersQoderProbe(w, r)
	case "qoder_credits":
		s.adminRelayProvidersQoderCredits(w, r)
	case "qoder_checkin":
		s.adminRelayProvidersQoderCheckin(w, r)
	case "qoder_web_search":
		s.adminRelayQoderWebSearch(w, r)
	case "qoder_image_search":
		s.adminRelayQoderImageSearch(w, r)
	case "qoder_draw_image":
		s.adminRelayQoderDrawImage(w, r)
	case "qoder_video_submit":
		s.adminRelayQoderVideoSubmit(w, r)
	case "qoder_video_poll":
		s.adminRelayQoderVideoPoll(w, r)
	case "qwencode_device_start":
		s.adminRelayProvidersQwencodeDeviceStart(w, r)
	case "qwencode_device_poll":
		s.adminRelayProvidersQwencodeDevicePoll(w, r)
	case "geminicli_creds_check":
		s.adminRelayProvidersGeminicliCredsCheck(w, r)
	case "geminicli_probe":
		s.adminRelayProvidersGeminicliProbe(w, r)
	case "iflow_probe":
		s.adminRelayProvidersIflowProbe(w, r)
	case "kiro_device_start":
		s.adminRelayProvidersKiroDeviceStart(w, r)
	case "kiro_device_poll":
		s.adminRelayProvidersKiroDevicePoll(w, r)
	case "doubao_creds_check":
		s.adminRelayProvidersDoubaoCredsCheck(w, r)
	case "doubao_probe":
		s.adminRelayProvidersDoubaoProbe(w, r)
	default:
		apiErr(w, "未知反代路由: "+route, 400)
	}
}

// adminRelayProvidersQoderPatLogin qoder_pat_login 路由分支（从 adminRelayProviders 拆出）
func (s *Server) adminRelayProvidersQoderPatLogin(w http.ResponseWriter, r *http.Request) {
	s.adminRelayProvidersQoderPatLoginForOwner(w, r, 0)
}

// adminRelayProvidersQoderPatLoginForOwner 按角色分档：用户端失败只回脱敏文案。
func (s *Server) adminRelayProvidersQoderPatLoginForOwner(w http.ResponseWriter, r *http.Request, ownerUID int) {
	var body map[string]any
	if msg := decodeBodyInto(r, &body); msg != "" {
		apiErr(w, msg, 400)
		return
	}
	pat := strings.TrimSpace(strOf(body, "pat"))
	if pat == "" {
		apiErr(w, "请填写 Qoder PAT（pt- 开头）", 400)
		return
	}
	region := app.NormalizeQoderRegion(strOf(body, "region"))
	res := s.App.QoderExchangePAT(pat, region)
	if !res.OK {
		msg := res.Error
		if ownerUID > 0 {
			msg = "PAT 登录失败，请检查令牌或稍后重试"
		}
		apiErr(w, msg, 400)
		return
	}
	c := res.Credential
	prefix := ""
	if len(c.Token) > 6 {
		prefix = c.Token[:6] + "…"
	} else {
		prefix = c.Token + "…"
	}
	apiOK(w, map[string]any{
		"credential":    app.QoderSerializeCredential(c),
		"uid":           c.UID,
		"token_prefix":  prefix,
		"expires_at_ms": c.ExpiresAtMs,
		"has_refresh":   c.RefreshToken != "",
		"message":       "Qoder 凭据已生成，请粘贴到「密钥」框保存",
	})
}

// adminRelayProvidersQoderProbe qoder_probe 路由分支（从 adminRelayProviders 拆出）
func (s *Server) adminRelayProvidersQoderProbe(w http.ResponseWriter, r *http.Request, ownerUID ...int) {
	plain, keyID, msg := s.relayCredentialWithKey(r, ownerUID...)
	if msg != "" {
		apiErr(w, msg, 400)
		return
	}
	res := s.App.QoderProbeModels(map[string]any{}, plain, keyID)
	if !res.OK {
		apiErr(w, relayProbeUserMsg(ownerUID, res.Error), 400)
		return
	}
	apiOK(w, map[string]any{"count": res.Count, "models": res.Models})
}

// adminRelayProvidersQoderCredits qoder_credits 路由分支（从 adminRelayProviders 拆出）
func (s *Server) adminRelayProvidersQoderCredits(w http.ResponseWriter, r *http.Request, ownerUID ...int) {
	// 额度：主额度 + 加油包合并账（口径见 app/qoder_account.go）
	plain, keyID, msg := s.relayCredentialWithKey(r, ownerUID...)
	if msg != "" {
		apiErr(w, msg, 400)
		return
	}
	res := s.App.QoderFetchCredits(plain, keyID)
	if !res.OK {
		apiErr(w, relayProbeUserMsg(ownerUID, "查询额度失败："+res.Error), 400)
		return
	}
	apiOK(w, map[string]any{
		"remain":   res.Remain,
		"total":    res.Total,
		"consumed": res.Consumed,
		"ratio":    res.Ratio,
		"message":  res.Message,
	})
}

// adminRelayProvidersQoderCheckin qoder_checkin 路由分支（从 adminRelayProviders 拆出）
func (s *Server) adminRelayProvidersQoderCheckin(w http.ResponseWriter, r *http.Request, ownerUID ...int) {
	// 每日活动「领取」：真的发 POST claim（与 trae/workbuddy 的签到语义一致）
	plain, keyID, msg := s.relayCredentialWithKey(r, ownerUID...)
	if msg != "" {
		apiErr(w, msg, 400)
		return
	}
	res := s.App.QoderClaimCampaign(plain, keyID)
	switch res.State {
	case "claimed", "already", "unsupported":
		apiOK(w, map[string]any{"state": res.State, "message": relayProbeUserMsg(ownerUID, res.Message)})
	default:
		apiErr(w, relayProbeUserMsg(ownerUID, res.Message), 400)
	}
}

// adminRelayProvidersQwencodeDeviceStart qwencode_device_start 路由分支（从 adminRelayProviders 拆出）
func (s *Server) adminRelayProvidersQwencodeDeviceStart(w http.ResponseWriter, r *http.Request) {
	data, errMsg := s.App.QwenDeviceStart()
	if errMsg != "" {
		apiErr(w, errMsg, 400)
		return
	}
	apiOK(w, data)
}

// adminRelayProvidersQwencodeDevicePoll qwencode_device_poll 路由分支（从 adminRelayProviders 拆出）
func (s *Server) adminRelayProvidersQwencodeDevicePoll(w http.ResponseWriter, r *http.Request) {
	var body map[string]any
	if msg := decodeBodyInto(r, &body); msg != "" {
		apiOK(w, map[string]any{"status": "error", "error": msg})
		return
	}
	deviceCode := strings.TrimSpace(strOf(body, "device_code"))
	if !qwencodeDeviceCodeRe.MatchString(deviceCode) {
		apiOK(w, map[string]any{"status": "error", "error": "设备码格式不正确，请重新发起登录"})
		return
	}
	res := s.App.QwenDevicePoll(deviceCode)
	switch strOf(res, "status") {
	case "pending":
		out := map[string]any{"status": "pending"}
		if b, ok := res["slow_down"].(bool); ok && b {
			out["slow_down"] = true
		}
		apiOK(w, out)
	case "ok":
		c, _ := res["credential"].(*app.QwenCredential)
		if c == nil {
			apiOK(w, map[string]any{"status": "error", "error": "授权成功但凭据解析失败，请重试"})
			return
		}
		apiOK(w, map[string]any{
			"status":        "ok",
			"credential":    app.QwenSerializeCredential(c),
			"has_refresh":   c.RefreshToken != "",
			"expires_at_ms": c.ExpiresAtMs,
			"message":       "授权成功，请把凭据 JSON 粘贴到「密钥」框保存",
		})
	default:
		apiOK(w, map[string]any{"status": "error", "error": strOf(res, "error")})
	}
}

// ---- 合并自 adminrelayproviders_part2.go ----

// 本文件由 adminrelayproviders.go 按职责拆分而来（原文件超 200 行硬上限）。

// adminRelayProvidersGeminicliCredsCheck geminicli_creds_check 路由分支（从 adminRelayProviders 拆出）
func (s *Server) adminRelayProvidersGeminicliCredsCheck(w http.ResponseWriter, r *http.Request, ownerUID ...int) {
	plain, keyID, msg := s.relayCredentialWithKey(r, ownerUID...)
	if msg != "" {
		apiErr(w, msg, 400)
		return
	}
	c := app.GeminiParseCredential(plain)
	if c == nil {
		apiOK(w, map[string]any{
			"ok": false, "project": "", "expires_in": 0,
			"error": "凭据不是合法的 oauth_creds.json：需含 access_token 或 refresh_token",
		})
		return
	}
	res := s.App.GeminiRefreshToken(c)
	if !res.OK || res.Credential == nil {
		apiOK(w, map[string]any{
			"ok": false, "project": "", "expires_in": 0,
			"error":         res.Error,
			"upstream_http": res.HTTP,
			"upstream_body": app.TruncRunes(res.Body, 1200),
		})
		return
	}
	fresh := res.Credential
	s.App.GeminiPersistCredential(fresh, keyID)
	proj := s.App.GeminiLoadCodeAssist(fresh)
	expiresIn := 0
	if remain := (fresh.ExpiresAtMs - app.NowMs()) / 1000; remain > 0 {
		expiresIn = int(remain)
	}
	if !proj.OK {
		apiOK(w, map[string]any{
			"ok": false, "project": "", "expires_in": expiresIn,
			"error":         proj.Error,
			"token_prefix":  app.GeminiTokenPrefix(fresh.AccessToken),
			"upstream_http": proj.HTTP,
			"upstream_body": app.TruncRunes(proj.Body, 1200),
		})
		return
	}
	apiOK(w, map[string]any{
		"ok":           true,
		"project":      proj.Project,
		"expires_in":   expiresIn,
		"error":        "",
		"token_prefix": app.GeminiTokenPrefix(fresh.AccessToken),
		"has_refresh":  fresh.RefreshToken != "",
		"message":      "凭据可用：已成功续期并发现项目号，直接保存即可（首次转发会自动回写项目号）",
	})
}

// adminRelayProvidersGeminicliProbe geminicli_probe 路由分支（从 adminRelayProviders 拆出）
func (s *Server) adminRelayProvidersGeminicliProbe(w http.ResponseWriter, r *http.Request, ownerUID ...int) {
	plain, keyID, msg := s.relayCredentialWithKey(r, ownerUID...)
	if msg != "" {
		apiErr(w, msg, 400)
		return
	}
	res := s.App.GeminiProbeModels(map[string]any{}, plain, keyID)
	if !res.OK {
		apiErr(w, relayProbeUserMsg(ownerUID, res.Error), 400)
		return
	}
	apiOK(w, map[string]any{
		"ok":      true,
		"count":   res.Count,
		"models":  res.Models,
		"source":  "static",
		"message": "Gemini CLI 目录为静态列表（Code Assist 无公开模型接口），已用凭据完成连通性校验",
	})
}

// adminRelayProvidersIflowProbe iflow_probe 路由分支（从 adminRelayProviders 拆出）
func (s *Server) adminRelayProvidersIflowProbe(w http.ResponseWriter, r *http.Request) {
	// iFlow 无 OAuth，凭据就是裸 Key；没有凭据时用渠道专属文案（与 PHP 一致），
	// 不要落到通用的「请提供 credential / source_id」提示。
	body, berr := decodeJSONBody(r)
	if berr != nil {
		apiErr(w, "请求体必须是合法的 JSON", 400)
		return
	}
	plain := strings.TrimSpace(strOf(body, "credential"))
	if plain == "" {
		plain = strings.TrimSpace(firstOf(body, "api_key", "apiKey"))
	}
	if plain == "" {
		apiErr(w, "缺少 iFlow API Key：请先在「密钥」框填写控制台签发的 Key", 400)
		return
	}
	cred := app.IFlowParseCredential(plain)
	if cred == nil {
		apiErr(w, "iFlow API Key 格式不正确：请填写裸 Key，或粘贴 {\"apiKey\":\"...\"} JSON", 400)
		return
	}
	res := s.App.IFlowRemoteModels(cred.APIKey, false)
	if !res.OK {
		// 失败日志只用前 4 位 + 长度，绝不打印明文
		log.Printf("iflow_probe failed key=%s err=%s", app.IFlowMaskKey(cred.APIKey), res.Error)
		apiErr(w, res.Error, 400)
		return
	}
	// apiOK 统一加顶层 ok，这里只放业务数据
	apiOK(w, map[string]any{
		"count": res.Count, "models": res.Models, "source": res.Source,
	})
}

// adminRelayProvidersKiroDeviceStart kiro_device_start 路由分支（从 adminRelayProviders 拆出）
func (s *Server) adminRelayProvidersKiroDeviceStart(w http.ResponseWriter, r *http.Request) {
	var body map[string]any
	if msg := decodeBodyInto(r, &body); msg != "" {
		apiErr(w, msg, 400)
		return
	}
	// use_proxy 开关：设备码暂存通过 settings 表，无需代理开关（对齐 PHP 默认不传该参数）
	data, errMsg := s.App.KiroDeviceStart()
	if errMsg != "" {
		apiErr(w, errMsg, 400)
		return
	}
	apiOK(w, data)
}

// ---- 合并自 adminrelayproviders_part3.go ----

// 本文件由 adminrelayproviders.go 按职责拆分而来（原文件超 200 行硬上限）。

// adminRelayProvidersKiroDevicePoll kiro_device_poll 路由分支（从 adminRelayProviders 拆出）
func (s *Server) adminRelayProvidersKiroDevicePoll(w http.ResponseWriter, r *http.Request) {
	var body map[string]any
	if msg := decodeBodyInto(r, &body); msg != "" {
		apiErr(w, msg, 400)
		return
	}
	deviceCode := strings.TrimSpace(strOf(body, "device_code"))
	if !qwencodeDeviceCodeRe.MatchString(deviceCode) {
		// AWS 设备码是不透明串，形状与 Qwen 不同（含 ./~+ 等字符），这里放宽校验
		if !kiroDeviceCodeRe.MatchString(deviceCode) {
			apiOK(w, map[string]any{"status": "error", "error": "设备码格式不正确，请重新发起登录"})
			return
		}
	}
	res := s.App.KiroDevicePoll(deviceCode)
	switch strOf(res, "status") {
	case "ok":
		cred, _ := res["credential"].(*app.KiroCred)
		if cred == nil {
			apiOK(w, map[string]any{"status": "error", "error": "授权成功但凭据解析失败，请重试"})
			return
		}
		// 授权成功后立即自举 profileArn，避免推理时 403
		cred = s.App.KiroEnsureProfile(cred)
		hasProfile := cred.ProfileArn != ""
		out := map[string]any{
			"status":        "ok",
			"credential":    app.KiroSerializeCredential(cred),
			"has_refresh":   cred.RefreshToken != "",
			"has_profile":   hasProfile,
			"expires_at_ms": cred.ExpiresAtMs,
			"message":       "授权成功，请把凭据 JSON 粘贴到「密钥」框保存",
		}
		if !hasProfile {
			out["warning"] = "已拿到 token，但 ListAvailableProfiles 未返回 profileArn，推理可能 403；请稍后重试或检查网络"
		}
		apiOK(w, out)
	case "pending":
		out := map[string]any{"status": "pending"}
		if b, ok := res["slow_down"].(bool); ok && b {
			out["slow_down"] = true
		}
		apiOK(w, out)
	default:
		apiOK(w, map[string]any{"status": "error", "error": strOf(res, "error")})
	}

}

// decodeBodyInto 解析 JSON 请求体
func decodeBodyInto(r *http.Request, out *map[string]any) string {
	body, err := decodeJSONBody(r)
	if err != nil {
		return "请求体必须是合法的 JSON"
	}
	*out = body
	return ""
}

// firstOf 取第一个非空字符串字段
func firstOf(m map[string]any, keys ...string) string {
	for _, k := range keys {
		if v := strOf(m, k); strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}
