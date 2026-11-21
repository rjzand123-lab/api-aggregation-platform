// Kiro 设备码登录（AWS SSO OIDC，RFC 8628 变体）。
//
// 对齐 PHP common/kiro-device.php：
//  1. POST /client/register 注册公共客户端（每次登录新建，无需预置 clientId）
//  2. POST /device_authorization 申请 deviceCode / userCode / verificationUri
//  3. 管理员在浏览器授权，前端轮询 → POST /token 换 accessToken
//
// 发起与轮询是两个独立请求，clientId/clientSecret 不共享内存，因此暂存
// settings 表 `kiro_dev_<sha1(device_code)>`，10 分钟 TTL（对齐 PHP 的
// KIRO_DEVICE_TTL = 600）。
//
// 区域/端点拼接、region 校验复用 kiro_upstream.go 的 KiroOIDCURL / kiroRegionValid，
// 常量 KiroOIDCRegion / KiroClientVersion 也在该文件定义，此处不重复声明。
//
// 关联：internal/app/kiro_upstream.go（凭据结构与 OIDC 工具）、internal/httpsrv/adminrelayproviders.go（路由）
package app

import (
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// kiroDeviceTTL 暂存 TTL（秒），对齐 PHP KIRO_DEVICE_TTL
const kiroDeviceTTL = 600

// kiroDeviceGrant 设备码 grant type（对齐 PHP KIRO_DEVICE_GRANT）
const kiroDeviceGrant = "urn:ietf:params:oauth:grant-type:device_code"

// kiroStartURL 设备码授权入口（对齐 PHP KIRO_START_URL）
const kiroStartURL = "https://view.awsapps.com/start"

// kiroPendingKey 暂存键：device_code 只以哈希出现，不落明文键名
func kiroPendingKey(deviceCode string) string {
	sum := sha1.Sum([]byte(deviceCode))
	return "kiro_dev_" + hex.EncodeToString(sum[:])
}

// kiroSavePending 暂存待授权信息（clientId/clientSecret/region），10 分钟过期
func (a *App) kiroSavePending(deviceCode string, clientID, clientSecret, region string) error {
	data := map[string]any{
		"cid": clientID,
		"sec": clientSecret,
		"r":   region,
		"e":   a.Now().Unix() + kiroDeviceTTL,
		"dc":  deviceCode,
	}
	raw, err := json.Marshal(data)
	if err != nil {
		return err
	}
	if err := a.SettingPut(kiroPendingKey(deviceCode), string(raw)); err != nil {
		return err
	}
	// 清理本前缀过期项（与 PHP 一致，不阻断登录）
	a.kiroCleanupExpired()
	return nil
}

// kiroCleanupExpired 删除已过期的待授权项（顺带清理，失败不影响登录）
func (a *App) kiroCleanupExpired() {
	rows, err := a.DB.Query("SELECT skey, svalue FROM settings WHERE LEFT(skey, 9) = 'kiro_dev_' LIMIT 100")
	if err != nil {
		return
	}
	now := a.Now().Unix()
	del := make([]string, 0, 4)
	for _, row := range rows {
		var m map[string]any
		if json.Unmarshal([]byte(strOf(row, "svalue")), &m) != nil {
			continue
		}
		exp, _ := m["e"].(float64)
		if int64(exp) < now {
			del = append(del, strOf(row, "skey"))
		}
	}
	for _, key := range del {
		a.DB.Exec("DELETE FROM settings WHERE skey = ?", key)
	}
}

// kiroTakePending 读取待授权信息；不存在/过期返回 nil（轮询是重复动作，不删除）
func (a *App) kiroTakePending(deviceCode string) *kiroPending {
	raw := a.SettingGet(kiroPendingKey(deviceCode), "")
	if raw == "" {
		return nil
	}
	var m map[string]any
	if json.Unmarshal([]byte(raw), &m) != nil {
		return nil
	}
	exp, _ := m["e"].(float64)
	if int64(exp) < a.Now().Unix() {
		return nil
	}
	cid := strOf(m, "cid")
	if cid == "" {
		return nil
	}
	return &kiroPending{
		ClientID:     cid,
		ClientSecret: strOf(m, "sec"),
		Region:       firstNonEmptyStr(m, "r", KiroOIDCRegion),
	}
}

type kiroPending struct {
	ClientID     string
	ClientSecret string
	Region       string
}

// kiroForgetPending 删除待授权信息（授权成功 / 设备码作废）
func (a *App) kiroForgetPending(deviceCode string) {
	a.DB.Exec("DELETE FROM settings WHERE skey = ?", kiroPendingKey(deviceCode))
}

// kiroHTTP JSON POST（OIDC 端点只认 JSON），不抛异常
func (a *App) kiroHTTP(url string, payload map[string]any) (int, string, error) {
	raw, err := json.Marshal(payload)
	if err != nil {
		return 0, "", err
	}
	headers := []HeaderKV{
		{"Content-Type", "application/json"},
		{"Accept", "application/json"},
		{"User-Agent", "aws-sdk-js/1.0.34 KiroIDE-" + KiroClientVersion},
	}
	res := a.probeHTTP(http.MethodPost, url, headers, raw, 20*time.Second)
	if res.Err != nil {
		return 0, "", res.Err
	}
	return res.HTTP, string(res.Body), nil
}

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
