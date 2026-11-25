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
