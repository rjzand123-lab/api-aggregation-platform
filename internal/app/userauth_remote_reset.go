// 远端认证平台找回密码调用与平台故障判定。
package app

import (
	"net/http"
	"strings"
)

// RemoteAuthSendResetCode 在平台发起密码重置（发送重置验证码）。
func (a *App) RemoteAuthSendResetCode(email string) (string, error) {
	base, prefix, secret, err := a.remoteAuthTarget()
	if err != nil {
		return "", err
	}
	out, err := remoteAuthPost(base, prefix, secret, "/api/v1/auth/password-reset", struct {
		Email string `json:"email"`
	}{Email: email}, "", &http.Client{Timeout: remoteAuthTimeout})
	return remoteAuthBindResult(out, err)
}

// RemoteAuthConfirmReset 在平台校验重置验证码并写入新密码。
func (a *App) RemoteAuthConfirmReset(email, code, password string) (string, error) {
	base, prefix, secret, err := a.remoteAuthTarget()
	if err != nil {
		return "", err
	}
	out, err := remoteAuthPost(base, prefix, secret, "/api/v1/auth/password-reset/confirm", struct {
		Email    string `json:"email"`
		Code     string `json:"code"`
		Password string `json:"password"`
	}{Email: email, Code: code, Password: password}, "", &http.Client{Timeout: remoteAuthTimeout})
	return remoteAuthBindResult(out, err)
}

// RemoteAuthPlatformFault 远端返回文案是否说明平台自身不可用（应回落本地）。
func RemoteAuthPlatformFault(msg string) bool {
	msg = strings.TrimSpace(msg)
	if msg == "" {
		return false
	}
	for _, key := range []string{"API Key", "签名", "未授权", "无权", "服务器", "系统", "平台", "不可用"} {
		if strings.Contains(msg, key) {
			return true
		}
	}
	return false
}
