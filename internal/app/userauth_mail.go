// 本地用户系统的验证码邮件发送（走邮箱网关 API）。
package app

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// UserAuthMailConfig 发信配置（沿用网关已有的邮箱 API 配置）
type UserAuthMailConfig struct {
	APIURL string
	APIKey string
	From   string
}

// UserAuthMailConfigFromSettings 从 settings 读取发信配置
func (a *App) UserAuthMailConfigFromSettings() UserAuthMailConfig {
	return UserAuthMailConfig{
		APIURL: strings.TrimSpace(a.SettingGet("user_auth_mail_api_url", "")),
		APIKey: strings.TrimSpace(a.SettingGet("user_auth_mail_api_key", "")),
		From:   strings.TrimSpace(a.SettingGet("user_auth_mail_from", "")),
	}
}

// SendUserAuthMail 通过邮箱网关发送验证码邮件
func (a *App) SendUserAuthMail(cfg UserAuthMailConfig, to, subject, body string) error {
	if cfg.APIURL == "" || cfg.APIKey == "" {
		return errors.New("邮件服务未配置")
	}
	payload := map[string]string{"to": to, "subject": subject, "body": body}
	if cfg.From != "" {
		payload["from"] = cfg.From
	}
	data, _ := json.Marshal(payload)
	req, err := http.NewRequest(http.MethodPost, cfg.APIURL, bytes.NewReader(data))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+cfg.APIKey)
	client := &http.Client{Timeout: 10 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	respBody, _ := io.ReadAll(io.LimitReader(resp.Body, 1024))
	if resp.StatusCode != 200 {
		return fmt.Errorf("邮件服务返回 HTTP %d", resp.StatusCode)
	}
	var result map[string]any
	if err := json.Unmarshal(respBody, &result); err != nil {
		return errors.New("邮件服务返回格式异常")
	}
	if ok, _ := result["ok"].(bool); !ok {
		return errors.New("邮件发送失败")
	}
	return nil
}

// UserAuthMailBody 验证码邮件正文
func UserAuthMailBody(appName, code, action string, expireMinutes int) string {
	return fmt.Sprintf(
		"<div style=\"max-width:480px;margin:0 auto;padding:30px;font-family:Arial,sans-serif;background:#fff;border:1px solid #eee;border-radius:8px\">"+
			"<h2 style=\"color:#333;text-align:center\">%s</h2>"+
			"<p style=\"color:#666;font-size:14px;text-align:center\">您正在%s，验证码如下：</p>"+
			"<div style=\"padding:20px;background:#eef2ff;border-radius:6px;text-align:center;margin:20px 0\">"+
			"<span style=\"font-size:32px;font-weight:bold;letter-spacing:8px;color:#4f46e5\">%s</span></div>"+
			"<p style=\"color:#999;font-size:12px;text-align:center\">验证码 %d 分钟内有效，请勿转发给他人。</p></div>",
		appName, action, code, expireMinutes)
}
