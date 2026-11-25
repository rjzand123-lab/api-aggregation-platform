// 本文件由 kiro_device.go 按职责拆分而来（原文件超 200 行硬上限）。
package app

import (
	"encoding/json"
	"net/http"
	"strings"
	"time"
)

// kiroProfileFetch 拉取 profileArn（依次尝试旧/新端点）；全失败返回空串
//
// 对齐 PHP kiro_profile_fetch：GET 两个端点，从 profiles[].arn 取第一个。
func (a *App) kiroProfileFetch(accessToken, region string) string {
	// kiro_profile_urls 的端点
	urls := []string{
		"https://codewhisperer." + region + ".amazonaws.com/ListAvailableProfiles",
		"https://runtime." + region + ".kiro.dev/ListAvailableProfiles",
	}
	for _, u := range urls {
		headers := []HeaderKV{
			{"Authorization", "Bearer " + accessToken},
			{"Content-Type", "application/x-amz-json-1.0"},
			{"Accept", "application/json"},
			{"User-Agent", "aws-sdk-js/1.0.34 ua/2.1 os/linux lang/js api/codewhispererstreaming#1.0.34 m/E KiroIDE-" + KiroClientVersion},
		}
		res := a.probeHTTP(http.MethodGet, u, headers, nil, 20*time.Second)
		if res.Err != nil || res.HTTP < 200 || res.HTTP >= 300 {
			continue
		}
		var j map[string]any
		if json.Unmarshal(res.Body, &j) != nil {
			continue
		}
		profiles, _ := j["profiles"].([]any)
		for _, p := range profiles {
			pm, ok := p.(map[string]any)
			if !ok {
				continue
			}
			arn := strings.TrimSpace(firstNonEmptyStr(pm, "arn", "profileArn"))
			if arn != "" {
				return arn
			}
		}
	}
	return ""
}

// KiroEnsureProfile 确保凭据带 profileArn：缺失时联网取一次
//
// 对齐 PHP kiro_ensure_profile。取不到时原样返回（由上游 403 暴露具体原因，
// 不在这里吞掉凭据）。
func (a *App) KiroEnsureProfile(cred *KiroCred) *KiroCred {
	if cred.ProfileArn != "" {
		return cred
	}
	region := cred.Region
	if !kiroRegionValid(region) {
		region = KiroOIDCRegion
	}
	cred.ProfileArn = a.kiroProfileFetch(cred.AccessToken, region)
	return cred
}

// kiroCredentialFromToken 从 token 响应构造凭据（对齐 PHP kiro_credential_from_token）
//
// profileArn 留空：授权成功后需调 ListAvailableProfiles 自举，由路由层补齐。
func (a *App) kiroCredentialFromToken(j map[string]any, pending *kiroPending) *KiroCred {
	expiresIn := firstInt(j, "expiresIn")
	if expiresIn <= 0 {
		expiresIn = firstInt(j, "expires_in")
	}
	var expMs int64
	if expiresIn > 0 {
		expMs = a.Now().UnixMilli() + int64(expiresIn)*1000
	} else {
		expMs = a.Now().UnixMilli() + 3600000
	}
	return &KiroCred{
		ClientID:     pending.ClientID,
		ClientSecret: pending.ClientSecret,
		AccessToken:  strings.TrimSpace(firstNonEmptyStr(j, "accessToken", "access_token")),
		RefreshToken: strings.TrimSpace(firstNonEmptyStr(j, "refreshToken", "refresh_token")),
		ExpiresAtMs:  expMs,
		ProfileArn:   "", // 授权成功后需自举
		Region:       pending.Region,
	}
}
