// 本文件由 adminrelayproviders.go 按职责拆分而来（原文件超 200 行硬上限）。
package httpsrv

import (
	"aiapigo/internal/app"
	"net/http"
	"strings"
)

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

// truncateStr 按字符截断（对应 PHP mb_substr）
func truncateStr(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n])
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
