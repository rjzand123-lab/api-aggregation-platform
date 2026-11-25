// Kiro 渠道：凭据结构与上游请求构造（对应 PHP common/kiro-auth.php + kiro-upstream.php）。
//
// Kiro 走 AWS SSO OIDC（Builder ID）设备码登录，上游是私有 JSON +
// AWS Event Stream 二进制帧（见 kiro_eventstream.go / kiro_stream.go）。
package app

import (
	"crypto/rand"
	"encoding/json"
	"strings"
)

// Kiro 常量（与 PHP 一致）
const (
	// KiroOIDCRegion 缺省 SSO 区域（Builder ID 实测可用）
	KiroOIDCRegion = "us-east-1"
	// KiroClientVersion 伪装客户端版本（上游升级后若被拒需同步调整）
	KiroClientVersion = "0.11.63"
	// KiroRefreshAheadMs access token 提前续期阈值（AWS 有效期约 1h）
	KiroRefreshAheadMs = 600000
)

// KiroCred Kiro 凭据
type KiroCred struct {
	ClientID     string
	ClientSecret string
	AccessToken  string
	RefreshToken string
	ExpiresAtMs int64
	ProfileArn   string
	Region       string
}

// KiroParseCredential 解析凭据明文；形状不符返回 nil
//
// 不把任意文本当凭据发给上游。
func KiroParseCredential(plain string) *KiroCred {
	plain = strings.TrimSpace(plain)
	if plain == "" || len(plain) > 8192 || !strings.HasPrefix(plain, "{") {
		return nil
	}
	var j map[string]any
	if json.Unmarshal([]byte(plain), &j) != nil {
		return nil
	}
	access := strings.TrimSpace(firstNonEmpty(strOf(j, "accessToken"), strOf(j, "access_token")))
	if access == "" || len(access) > 8192 {
		return nil
	}
	region := strOf(j, "region")
	if !kiroRegionValid(region) {
		region = KiroOIDCRegion
	}
	exp := int64(intOf(j, "expiresAtMs"))
	if exp == 0 {
		exp = int64(intOf(j, "expiry_date"))
	}
	return &KiroCred{
		ClientID:     strings.TrimSpace(firstNonEmpty(strOf(j, "clientId"), strOf(j, "client_id"))),
		ClientSecret: strings.TrimSpace(firstNonEmpty(strOf(j, "clientSecret"), strOf(j, "client_secret"))),
		AccessToken:  access,
		RefreshToken: strings.TrimSpace(firstNonEmpty(strOf(j, "refreshToken"), strOf(j, "refresh_token"))),
		ExpiresAtMs:  exp,
		ProfileArn:   strings.TrimSpace(firstNonEmpty(strOf(j, "profileArn"), strOf(j, "profile_arn"))),
		Region:       region,
	}
}

// KiroSerializeCredential 序列化凭据（空字段保留，与 PHP 一致）
func KiroSerializeCredential(c *KiroCred) string {
	j := map[string]any{
		"clientId":     c.ClientID,
		"clientSecret": c.ClientSecret,
		"accessToken":  c.AccessToken,
		"refreshToken": c.RefreshToken,
		"expiresAtMs":  c.ExpiresAtMs,
		"profileArn":   c.ProfileArn,
		"region":       c.Region,
	}
	b, _ := json.Marshal(j)
	return string(b)
}

// KiroNeedsRefresh 距过期不足阈值即需续期；有效期未知时不盲目刷新
func KiroNeedsRefresh(c *KiroCred) bool {
	if c.ExpiresAtMs <= 0 {
		return false
	}
	return c.ExpiresAtMs - nowMilli() < KiroRefreshAheadMs
}

// kiroRegionValid 区域白名单校验（不把任意输入拼进主机名）
func kiroRegionValid(r string) bool {
	return kiroRegionRegex.MatchString(r)
}

// kiroRegionRegex 匹配 us-east-1 这类区域名
var kiroRegionRegex = regionRegex()

// KiroOIDCURL 拼 OIDC 端点地址（region 白名单校验）
func KiroOIDCURL(path, region string) string {
	if !kiroRegionValid(region) {
		region = KiroOIDCRegion
	}
	return "https://oidc." + region + ".amazonaws.com" + path
}

// KiroMachineID 机器号（由 clientId 派生）
func KiroMachineID(c *KiroCred) string {
	sum := sha1Sum("kiro-" + c.ClientID)
	return sum[:32]
}

// KiroUserAgent 伪装成 Kiro IDE 的 aws-sdk-js UA
func KiroUserAgent(c *KiroCred) string {
	mid := KiroMachineID(c)
	return "aws-sdk-js/1.0.34 ua/2.1 os/linux lang/js md/nodejs#22.19.0 " +
		"api/codewhispererstreaming#1.0.34 m/E KiroIDE-" + KiroClientVersion + "-" + mid
}

// KiroUUID4 RFC 4122 v4 UUID（amz-sdk-invocation-id）
func KiroUUID4() string {
	b := make([]byte, 16)
	rand.Read(b)
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return formatUUID(b)
}

// KiroMapModel 模型别名映射：OpenAI 侧习惯用连字符，Kiro 上游用点号
func KiroMapModel(model string) string {
	aliases := map[string]string{
		"claude-sonnet-4-5": "claude-sonnet-4.5",
		"claude-sonnet-4-6": "claude-sonnet-4.6",
		"claude-haiku-4-5":  "claude-haiku-4.5",
		"claude-opus-4-5":   "claude-opus-4.5",
		"claude-opus-4-6":   "claude-opus-4.6",
		"claude-opus-4-7":   "claude-opus-4.7",
		"deepseek-v3.2":     "deepseek-3.2",
		"deepseek-v3-2":     "deepseek-3.2",
		"qwen3-coder":       "qwen3-coder-next",
	}
	m := strings.TrimSpace(model)
	if v, ok := aliases[m]; ok {
		return v
	}
	return m
}

// KiroEndpoint 推理地址：源 base_url 优先，否则按区域拼默认端点
func KiroEndpoint(src map[string]any, c *KiroCred) string {
	base := strings.TrimSpace(strOf(src, "base_url"))
	if base != "" {
		return strings.TrimRight(base, "/")
	}
	return "https://codewhisperer." + c.Region + ".amazonaws.com/generateAssistantResponse"
}
