// Kiro 渠道：凭据结构与上游请求构造（对应 PHP common/kiro-auth.php + kiro-upstream.php）。
//
// Kiro 走 AWS SSO OIDC（Builder ID）设备码登录，上游是私有 JSON +
// AWS Event Stream 二进制帧（见 kiro_eventstream.go / kiro_stream.go）。
package app

import (
	"crypto/rand"
	"crypto/sha1"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"time"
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
	ExpiresAtMs  int64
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
	return c.ExpiresAtMs-nowMs() < KiroRefreshAheadMs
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

// ---- 合并自 kiro_upstream_part2.go ----

// 本文件由 kiro_upstream.go 按职责拆分而来（原文件超 200 行硬上限）。

// KiroBuildRequest 构造 Kiro 上游请求
func (a *App) KiroBuildRequest(src map[string]any, cred *KiroCred, body map[string]any, stream bool) (*UpstreamRequest, error) {
	if cred.AccessToken == "" {
		return nil, fmt.Errorf("Kiro 渠道凭据不可用：缺少 accessToken，请重新做设备码登录")
	}
	if cred.ProfileArn == "" {
		return nil, fmt.Errorf("Kiro 渠道缺少 profileArn：请重新登录，或检查 ListAvailableProfiles 是否可访问")
	}

	model := KiroMapModel(strings.TrimSpace(strOf(body, "model")))
	if model == "" {
		return nil, fmt.Errorf("缺少模型名")
	}

	split := KiroSplitMessages(messagesOf(body), model)
	payload := map[string]any{
		"conversationState": map[string]any{
			"chatTriggerType": "MANUAL",
			"currentMessage": map[string]any{
				"userInputMessage": map[string]any{
					"content": split["current"],
					"modelId": model,
					"origin":  "AI_EDITOR",
					"userInputMessageContext": map[string]any{
						"tools": KiroTools(body),
					},
				},
			},
		},
		"profileArn": cred.ProfileArn,
	}
	if history, ok := split["history"].([]any); ok && len(history) > 0 {
		payload["conversationState"].(map[string]any)["history"] = history
	}

	raw, err := encodeJSON(payload)
	if err != nil {
		return nil, err
	}
	headers := KiroUpstreamHeaders(cred)
	headers = mergeExtraHeaders(headers, strOf(src, "extra_headers"))

	return &UpstreamRequest{
		URL:     KiroEndpoint(src, cred),
		Headers: headers,
		Payload: raw,
	}, nil
}

// KiroUpstreamHeaders 上游请求头
func KiroUpstreamHeaders(c *KiroCred) []HeaderKV {
	return []HeaderKV{
		{"Authorization", "Bearer " + c.AccessToken},
		{"Content-Type", "application/x-amz-json-1.0"},
		{"Accept", "application/json"},
		{"x-amz-target", "AmazonCodeWhispererStreamingService.GenerateAssistantResponse"},
		{"x-amz-user-agent", "aws-sdk-js/1.0.34 KiroIDE-" + KiroClientVersion + "-" + KiroMachineID(c)},
		{"x-amzn-codewhisperer-optout", "true"},
		{"x-amzn-kiro-agent-mode", "vibe"},
		{"amz-sdk-invocation-id", KiroUUID4()},
		{"amz-sdk-request", "attempt=1; max=1"},
		{"User-Agent", KiroUserAgent(c)},
	}
}

// ---------------------------------------------------------------- 工具

func messagesOf(body map[string]any) []any {
	if msgs, ok := body["messages"].([]any); ok {
		return msgs
	}
	return nil
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if v != "" {
			return v
		}
	}
	return ""
}

// formatUUID 把 16 字节摘要格式化成 8-4-4-4-12 的 UUID 文本
// 详细决策记录已移入知识库与提交说明。
func formatUUID(b []byte) string {
	h := hex.EncodeToString(b)
	if len(h) < 32 {
		return h
	}
	return h[0:8] + "-" + h[8:12] + "-" + h[12:16] + "-" + h[16:20] + "-" + h[20:32]
}

var _ = binary.BigEndian

// ---------------------------------------------------------------- 本地工具

// sha1Sum 计算 SHA1 十六进制摘要
func sha1Sum(s string) string {
	sum := sha1.Sum([]byte(s))
	return hex.EncodeToString(sum[:])
}

// regionRegex 返回区域名正则（缓存复用）
func regionRegex() *regexp.Regexp {
	re := regexp.MustCompile(`^[a-z]{2}-[a-z]+-\d$`)
	return re
}

// ---- 合并自 kiro_upstream_part3.go ----

// 本文件由 kiro_upstream.go 按职责拆分而来（原文件超 200 行硬上限）。

// KiroRefreshToken 用 refresh_token 换新 token（对齐 PHP kiro_refresh_token）
//
// AWS 每次 refresh 可能轮换 refreshToken，并发续期会把旧 token 用废，
// 因此回写前抢 Redis 短锁；没抢到返回 nil，调用方沿用手上的 token。
func (a *App) KiroRefreshToken(c *KiroCred, sourceKeyID int) *KiroCred {
	if c.RefreshToken == "" || c.ClientID == "" || c.ClientSecret == "" {
		return nil
	}

	// 并发锁（与 PHP kiro_refresh_and_persist 一致）
	if sourceKeyID > 0 && a.Redis != nil {
		locked, err := a.Redis.SetNXEx("kiro_refresh_lock:"+Itoa(sourceKeyID), "1", 20)
		if err != nil || !locked {
			return nil
		}
		defer a.Redis.Del("kiro_refresh_lock:" + Itoa(sourceKeyID))
	}

	url := KiroOIDCURL("/token", c.Region)
	body, _ := json.Marshal(map[string]any{
		"clientId":     c.ClientID,
		"clientSecret": c.ClientSecret,
		"grantType":    "refresh_token",
		"refreshToken": c.RefreshToken,
	})
	headers := []HeaderKV{
		{"Content-Type", "application/json"},
		{"Accept", "application/json"},
		{"User-Agent", "aws-sdk-js/1.0.34 KiroIDE-" + KiroClientVersion},
	}
	up := &UpstreamRequest{URL: url, Headers: headers, Payload: body}
	res := a.forwardRaw(up, 20*time.Second)
	if res.Err != nil || res.HTTP < 200 || res.HTTP >= 300 {
		return nil
	}
	var j map[string]any
	if json.Unmarshal(res.Body, &j) != nil {
		return nil
	}
	access := strings.TrimSpace(firstNonEmpty(strOf(j, "accessToken"), strOf(j, "access_token")))
	if access == "" {
		return nil
	}

	// kiro_credential_from_token
	exp := nowMs() + 3600000
	if in := strOf(j, "expiresIn"); in != "" {
		if f, ok := toFloat(in); ok && f > 0 {
			exp = (time.Now().Unix() + int64(f)) * 1000
		}
	} else if in2 := strOf(j, "expires_in"); in2 != "" {
		if f, ok := toFloat(in2); ok && f > 0 {
			exp = (time.Now().Unix() + int64(f)) * 1000
		}
	}
	refresh := firstNonEmpty(strOf(j, "refreshToken"), strOf(j, "refresh_token"))
	if refresh == "" {
		refresh = c.RefreshToken
	}
	fresh := &KiroCred{
		ClientID:     c.ClientID,
		ClientSecret: c.ClientSecret,
		AccessToken:  access,
		RefreshToken: refresh,
		ExpiresAtMs:  exp,
		ProfileArn:   c.ProfileArn,
		Region:       c.Region,
	}

	// 回写 source_keys
	if sourceKeyID > 0 {
		if enc, err := a.KeyEncrypt(KiroSerializeCredential(fresh)); err == nil {
			a.DB.Exec("UPDATE source_keys SET key_value = ? WHERE id = ?", enc, sourceKeyID)
		}
	}
	return fresh
}
