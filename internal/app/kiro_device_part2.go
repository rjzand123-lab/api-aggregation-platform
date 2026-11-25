// 本文件由 kiro_device.go 按职责拆分而来（原文件超 200 行硬上限）。
package app

import (
	"encoding/json"
	"strconv"
	"strings"
)

// KiroDeviceStart 发起设备码登录：注册客户端 + 申请设备码
//
// 返回 (data, errMsg)；data 为 PHP 的返回体，errMsg 非空表示失败。
func (a *App) KiroDeviceStart() (map[string]any, string) {
	// 1. 注册 OIDC 公共客户端
	httpCode, body, err := a.kiroHTTP(KiroOIDCURL("/client/register", KiroOIDCRegion), map[string]any{
		"clientName": "kiro-cli",
		"clientType": "public",
		"scopes":     []string{"codewhisperer:completions", "codewhisperer:analysis", "codewhisperer:conversations"},
		"grantTypes": []string{kiroDeviceGrant, "refresh_token"},
	})
	if err != nil || httpCode < 200 || httpCode >= 300 {
		msg := "AWS 客户端注册失败（检查服务器到 oidc.us-east-1.amazonaws.com 的网络/代理）"
		if err != nil {
			msg += "：" + err.Error()
		}
		return nil, msg
	}
	var j map[string]any
	if json.Unmarshal([]byte(body), &j) != nil || j == nil {
		return nil, "客户端注册返回非 JSON"
	}
	clientID := strings.TrimSpace(strOf(j, "clientId"))
	clientSecret := strings.TrimSpace(strOf(j, "clientSecret"))
	if clientID == "" || clientSecret == "" {
		return nil, "客户端注册未返回 clientId/clientSecret"
	}

	// 2. 申请设备码
	httpCode, body, err = a.kiroHTTP(KiroOIDCURL("/device_authorization", KiroOIDCRegion), map[string]any{
		"clientId":     clientID,
		"clientSecret": clientSecret,
		"startUrl":     kiroStartURL,
	})
	if err != nil || httpCode < 200 || httpCode >= 300 {
		msg := "设备码申请失败（HTTP " + strconv.Itoa(httpCode)
		if err != nil {
			msg += "：" + err.Error()
		}
		return nil, msg + "）"
	}
	var d map[string]any
	if json.Unmarshal([]byte(body), &d) != nil || d == nil {
		return nil, "设备码响应不是 JSON"
	}
	deviceCode := strings.TrimSpace(firstNonEmptyStr(d, "deviceCode", "device_code"))
	userCode := strings.TrimSpace(firstNonEmptyStr(d, "userCode", "user_code"))
	verificationURI := strings.TrimSpace(firstNonEmptyStr(d, "verificationUri", "verification_uri"))
	verificationURIComplete := strings.TrimSpace(firstNonEmptyStr(d, "verificationUriComplete", "verification_uri_complete"))
	if deviceCode == "" || userCode == "" {
		errMsg := strings.TrimSpace(strOf(d, "error"))
		if errMsg != "" {
			errMsg = "（" + errMsg + "）"
		}
		return nil, "设备码响应缺少字段" + errMsg
	}

	// 暂存待授权信息
	if err := a.kiroSavePending(deviceCode, clientID, clientSecret, KiroOIDCRegion); err != nil {
		return nil, "设备码已申请成功，但暂存客户端信息失败（settings 表写入异常），请重试"
	}

	expiresIn := firstInt(d, "expiresIn")
	if expiresIn <= 0 {
		expiresIn = firstInt(d, "expires_in")
	}
	if expiresIn <= 0 {
		expiresIn = 600
	}
	interval := firstInt(d, "interval")
	if interval <= 0 {
		interval = 5
	}

	url := verificationURIComplete
	if url == "" {
		url = verificationURI
	}
	return map[string]any{
		"verification_url": url,
		"user_code":        userCode,
		"device_code":      deviceCode,
		"expires_in":       expiresIn,
		"interval":         interval,
		"region":           KiroOIDCRegion,
	}, ""
}

// KiroDevicePoll 轮询一次授权结果
//
// 返回 map：status 字段为 ok / pending / error。
func (a *App) KiroDevicePoll(deviceCode string) map[string]any {
	pending := a.kiroTakePending(deviceCode)
	if pending == nil {
		return map[string]any{"status": "error", "error": "设备码已过期或不存在，请重新发起登录"}
	}

	httpCode, body, err := a.kiroHTTP(KiroOIDCURL("/token", pending.Region), map[string]any{
		"clientId":     pending.ClientID,
		"clientSecret": pending.ClientSecret,
		"grantType":    kiroDeviceGrant,
		"deviceCode":   deviceCode,
		"codeVerifier": "",
	})
	if err != nil {
		return map[string]any{"status": "error", "error": "连不上 AWS 授权服务器：" + err.Error()}
	}
	var j map[string]any
	if json.Unmarshal([]byte(body), &j) != nil || j == nil {
		return map[string]any{"status": "error", "error": "授权服务器返回非 JSON（HTTP " + strconv.Itoa(httpCode) + "）"}
	}

	accessToken := strings.TrimSpace(firstNonEmptyStr(j, "accessToken", "access_token"))
	if httpCode >= 200 && httpCode < 300 && accessToken != "" {
		cred := a.kiroCredentialFromToken(j, pending)
		a.kiroForgetPending(deviceCode)
		return map[string]any{"status": "ok", "credential": cred}
	}

	errName := strings.TrimSpace(strOf(j, "error"))
	switch errName {
	case "authorization_pending":
		return map[string]any{"status": "pending"}
	case "slow_down":
		return map[string]any{"status": "pending", "slow_down": true}
	case "expired_token":
		a.kiroForgetPending(deviceCode)
		return map[string]any{"status": "error", "error": "设备码已过期，请重新发起登录"}
	case "access_denied":
		a.kiroForgetPending(deviceCode)
		return map[string]any{"status": "error", "error": "管理员在授权页拒绝了本次登录"}
	}

	desc := strings.Join(strings.Fields(strOf(j, "error_description")), " ")
	desc = truncateString(desc, 160)
	msg := "授权失败（HTTP " + strconv.Itoa(httpCode)
	if errName != "" {
		msg += "，" + errName
	}
	if desc != "" {
		msg += "：" + desc
	}
	return map[string]any{"status": "error", "error": msg + "）"}
}
