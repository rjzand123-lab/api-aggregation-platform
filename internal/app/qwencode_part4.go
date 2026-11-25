// 本文件由 qwencode.go 按职责拆分而来（原文件超 200 行硬上限）。
package app

import (
	"encoding/json"
	"strconv"
	"strings"
)

// QwenDeviceStart 发起设备码登录
func (a *App) QwenDeviceStart() (map[string]any, string) {
	verifier, challenge := QwenPKCEPair()
	if verifier == "" {
		return nil, "生成 PKCE 参数失败"
	}
	httpCode, body, err := a.qwenHTTPForm(QwenDeviceCodeURL, map[string]string{
		"client_id":             QwenClientID,
		"scope":                 QwenScope,
		"code_challenge":        challenge,
		"code_challenge_method": "S256",
	})
	if err != nil {
		return nil, "连不上 Qwen 授权服务器：" + err.Error()
	}
	var j map[string]any
	if json.Unmarshal([]byte(body), &j) != nil || j == nil {
		// 阿里云 WAF 对陌生 IP 会返回 HTML 拦截页（405），此时不是协议错误
		return nil, "上游返回非 JSON（HTTP " + strconv.Itoa(httpCode) +
			"，可能被 Qwen 风控拦截，请稍后重试或改用代理）"
	}
	dc := strings.TrimSpace(strOf(j, "device_code"))
	uc := strings.TrimSpace(strOf(j, "user_code"))
	vu := strings.TrimSpace(firstNonEmptyStr(j, "verification_uri", "verification_url"))
	if dc == "" || uc == "" || vu == "" {
		errMsg := strings.TrimSpace(strOf(j, "error"))
		if errMsg != "" {
			errMsg = "（" + errMsg + "）"
		}
		return nil, "设备码响应缺少必需字段" + errMsg
	}
	if err := a.qwenSaveVerifier(dc, verifier); err != nil {
		return nil, "设备码已申请成功，但暂存 PKCE 校验串失败（settings 表写入异常），请重试"
	}
	expiresIn := firstInt(j, "expires_in")
	if expiresIn <= 0 {
		expiresIn = 900
	}
	interval := firstInt(j, "interval")
	if interval <= 0 {
		interval = 5
	}
	return map[string]any{
		"verification_url":          vu,
		"verification_uri_complete": strings.TrimSpace(strOf(j, "verification_uri_complete")),
		"user_code":                 uc,
		"device_code":               dc,
		"expires_in":                expiresIn,
		"interval":                  interval,
	}, ""
}

// QwenDevicePoll 轮询一次授权结果
//
// 返回 map 的 status 字段：ok / pending / error
func (a *App) QwenDevicePoll(deviceCode string) map[string]any {
	verifier := a.qwenTakeVerifier(deviceCode)
	if verifier == "" {
		return map[string]any{"status": "error", "error": "设备码已过期或不存在，请重新发起登录"}
	}
	httpCode, body, err := a.qwenHTTPForm(QwenTokenURL, map[string]string{
		"grant_type":    QwenDeviceGrant,
		"client_id":     QwenClientID,
		"device_code":   deviceCode,
		"code_verifier": verifier,
	})
	if err != nil {
		return map[string]any{"status": "error", "error": "连不上 Qwen 授权服务器：" + err.Error()}
	}
	var j map[string]any
	if json.Unmarshal([]byte(body), &j) != nil || j == nil {
		return map[string]any{"status": "error", "error": "上游返回非 JSON（HTTP " +
			strconv.Itoa(httpCode) + "，可能被 Qwen 风控拦截，请稍后重试或改用代理）"}
	}
	token := strings.TrimSpace(strOf(j, "access_token"))
	if httpCode >= 200 && httpCode < 300 && token != "" {
		a.qwenForgetVerifier(deviceCode)
		c := qwenCredentialFromToken(j, nil)
		return map[string]any{"status": "ok", "credential": c}
	}
	switch strOf(j, "error") {
	case "authorization_pending":
		return map[string]any{"status": "pending"}
	case "slow_down":
		return map[string]any{"status": "pending", "slow_down": true}
	case "expired_token":
		a.qwenForgetVerifier(deviceCode)
		return map[string]any{"status": "error", "error": "设备码已过期，请重新发起登录"}
	case "access_denied":
		a.qwenForgetVerifier(deviceCode)
		return map[string]any{"status": "error", "error": "管理员在授权页拒绝了本次登录"}
	}
	errName := strOf(j, "error")
	desc := strings.Join(strings.Fields(strOf(j, "error_description")), " ")
	desc = truncateString(desc, 160)
	msg := "授权失败（HTTP " + strconv.Itoa(httpCode)
	if errName != "" {
		msg += "，" + errName
	}
	if desc != "" {
		msg += "：" + desc
	}
	msg += "）"
	return map[string]any{"status": "error", "error": msg}
}
