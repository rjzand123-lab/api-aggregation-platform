// 反代渠道的专属管理员路由：Qoder / Qwen Code / Gemini CLI / iFlow。
//
// 对齐 PHP api/admin-routes/{qoder,qwencode,geminicli,iflow}.php：
//
//	qoder_pat_login        PAT → jobToken 交换，返回归一凭据 JSON
//	qoder_probe            用凭据拉一次模型目录
//	qwencode_device_start  申请设备码（PKCE），返回授权链接与 user_code
//	qwencode_device_poll   轮询一次授权结果
//	geminicli_creds_check  真实跑一次 refresh + loadCodeAssist
//	geminicli_probe        静态目录 + 凭据连通性校验
//	iflow_probe            打一次 GET /v1/models（端点不存在时退化静态表）
//
// 安全：全部 POST + 管理员会话 + CSRF；token 只在内存流转，
// 返回体只给前 6 位（token_prefix），上游错误体先脱敏再外传，不写日志。
package httpsrv

import (
	"aiapigo/internal/app"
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
	case "qoder_probe":
		s.adminRelayProvidersQoderProbe(w, r)
	case "qoder_credits":
		s.adminRelayProvidersQoderCredits(w, r)
	case "qoder_checkin":
		s.adminRelayProvidersQoderCheckin(w, r)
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
	res := s.App.QoderExchangePAT(pat)
	if !res.OK {
		apiErr(w, res.Error, 400)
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
		apiErr(w, res.Error, 400)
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
		apiErr(w, "查询额度失败："+res.Error, 400)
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
		apiOK(w, map[string]any{"state": res.State, "message": res.Message})
	default:
		apiErr(w, res.Message, 400)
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
