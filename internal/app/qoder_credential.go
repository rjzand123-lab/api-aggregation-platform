// Qoder 凭据模型与生命周期（protocol=qoder）。
//
// 凭据来源：官方 PAT（pt- 开头的个人访问令牌）经 OpenAPI 交换成 jobToken，
// 或网页授权/设备码登录后直接拿到 token + refreshToken。
// 这里负责：解析/序列化、过期判定、PAT 交换、refresh 续期、userinfo 取 uid。
package app

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"
)

// QoderRefreshAheadMs 提前续期阈值：token 24h 有效，提前 5 分钟换
const QoderRefreshAheadMs = 300000

// qoderRefreshLockTTL 续期并发锁 TTL（秒）
const qoderRefreshLockTTL = 20

// QoderCredential 凭据结构
type QoderCredential struct {
	Token            string
	RefreshToken     string
	UID              string
	MachineID        string
	ExpiresAtMs      int64
	PAT              string
	Region           string // china（默认）/ global
	OrganizationID   string
	OrganizationTags []string
	DataPolicyAgree  bool
}

// QoderUUID4 生成 RFC4122 v4 UUID
func QoderUUID4() string {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return ""
	}
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return formatUUID(b)
}

// qoderTokenShapeOK 裸令牌形状校验（pt- 前缀 / jt- 前缀，长度与字符集）
func qoderTokenShapeOK(s, prefix string) bool {
	if len(s) < 9 || len(s) > 203 || !strings.HasPrefix(s, prefix) {
		return false
	}
	for i := len(prefix); i < len(s); i++ {
		c := s[i]
		if c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '_' || c == '-' {
			continue
		}
		return false
	}
	return true
}

// QoderParseCredential 解析明文凭据；裸 jt- token 也接受（但无法自动续期）
func QoderParseCredential(plain string) *QoderCredential {
	plain = strings.TrimSpace(plain)
	if plain == "" || len(plain) > 4096 {
		return nil
	}
	if plain[0] != '{' {
		if !qoderTokenShapeOK(plain, "jt-") {
			return nil
		}
		return &QoderCredential{Token: plain}
	}
	var j map[string]any
	if err := json.Unmarshal([]byte(plain), &j); err != nil || j == nil {
		return nil
	}
	token := strings.TrimSpace(firstNonEmptyStr(j, "token", "accessToken"))
	if token == "" || len(token) > 200 {
		return nil
	}
	c := &QoderCredential{
		Token:           token,
		RefreshToken:    strings.TrimSpace(strOf(j, "refreshToken")),
		UID:             strings.TrimSpace(strOf(j, "uid")),
		MachineID:       strings.TrimSpace(strOf(j, "machineId")),
		ExpiresAtMs:     int64(firstInt(j, "expiresAtMs")),
		PAT:             strings.TrimSpace(strOf(j, "pat")),
		Region:          NormalizeQoderRegion(strOf(j, "region")),
		OrganizationID:  strings.TrimSpace(strOf(j, "organizationId")),
		DataPolicyAgree: boolOf(j, "dataPolicyAgree"),
	}
	if rawTags, ok := j["organizationTags"].([]any); ok {
		for _, t := range rawTags {
			if s, ok := t.(string); ok && strings.TrimSpace(s) != "" {
				c.OrganizationTags = append(c.OrganizationTags, strings.TrimSpace(s))
			}
		}
	}
	return c
}

// QoderSerializeCredential 序列化凭据（写库 / 返回管理员）
func QoderSerializeCredential(c *QoderCredential) string {
	out := map[string]any{
		"token":        c.Token,
		"refreshToken": c.RefreshToken,
		"uid":          c.UID,
		"machineId":    c.MachineID,
		"expiresAtMs":  c.ExpiresAtMs,
	}
	if c.PAT != "" {
		out["pat"] = c.PAT
	}
	if c.Region != "" {
		out["region"] = c.Region
	}
	if c.OrganizationID != "" {
		out["organizationId"] = c.OrganizationID
	}
	if len(c.OrganizationTags) > 0 {
		out["organizationTags"] = c.OrganizationTags
	}
	if c.DataPolicyAgree {
		out["dataPolicyAgree"] = true
	}
	b, err := json.Marshal(out)
	if err != nil {
		return ""
	}
	return string(b)
}

// qoderTokenExpiry 解析上游 expires_at（ISO / 秒 / 毫秒）或 expires_in（秒 / 毫秒）为毫秒时间戳
func qoderTokenExpiry(doc map[string]any) int64 {
	if at, ok := doc["expires_at"]; ok && at != nil {
		switch v := at.(type) {
		case string:
			for _, layout := range []string{time.RFC3339, "2006-01-02T15:04:05Z", "2006-01-02 15:04:05"} {
				if t, err := time.Parse(layout, v); err == nil {
					return t.Unix() * 1000
				}
			}
		default:
			if f, ok := toFloat(v); ok {
				if f < 1e12 {
					return int64(f * 1000)
				}
				return int64(f)
			}
		}
	}
	if in, ok := doc["expires_in"]; ok && in != nil {
		if f, ok := toFloat(in); ok && f > 0 {
			secs := f
			if secs >= 1e6 {
				secs = secs / 1000
			}
			return time.Now().Unix()*1000 + int64(secs*1000)
		}
	}
	return 0
}

// QoderNeedsRefresh 距过期不足阈值时判定需要续期（有效期未知视为不需要）
func QoderNeedsRefresh(c *QoderCredential) bool {
	if c == nil || c.ExpiresAtMs <= 0 {
		return false
	}
	return c.ExpiresAtMs-nowMs() < QoderRefreshAheadMs
}

// qoderOpenAPIHeaders OpenAPI 平面公共头
func qoderOpenAPIHeaders() []HeaderKV {
	return []HeaderKV{
		{"Content-Type", "application/json"},
		{"Accept", "application/json"},
		{"User-Agent", "qoder/" + QoderVersion},
		{"Cosy-Version", QoderVersion},
		{"Cosy-ClientType", QoderClientType},
		{"Cosy-MachineOS", qoderMachineOS()},
	}
}

// qoderHTTP 发一次 OpenAPI 请求
func (a *App) qoderHTTP(method, endpoint string, headers []HeaderKV, body string) (int, string, error) {
	var payload []byte
	if method == "POST" {
		payload = []byte(body)
	}
	res := a.probeHTTP(method, endpoint, headers, payload, 20*time.Second)
	if res.Err != nil {
		return 0, "", res.Err
	}
	return res.HTTP, string(res.Body), nil
}

// qoderFetchUID userinfo：普通 Bearer 即可（COSY 签名需要 uid）
func (a *App) qoderFetchUID(token, region string) string {
	reg := NormalizeQoderRegion(region)
	headers := []HeaderKV{
		{"Authorization", "Bearer " + token},
		{"Accept", "application/json"},
		{"User-Agent", "qoder/" + QoderVersion},
		{"Cosy-Version", QoderVersion},
		{"Cosy-ClientType", QoderClientType},
		{"Cosy-MachineOS", qoderMachineOS()},
	}
	code, body, err := a.qoderHTTP("GET", qoderOpenAPIBase(reg)+QoderOpenAPIUserInfoPath, headers, "")
	if err != nil || code < 200 || code >= 300 {
		return ""
	}
	var j map[string]any
	if json.Unmarshal([]byte(body), &j) != nil || j == nil {
		return ""
	}
	return strings.TrimSpace(strOf(j, "id"))
}

// QoderExchangeResult PAT 交换结果
type QoderExchangeResult struct {
	OK         bool
	Error      string
	Credential *QoderCredential
}

// QoderExchangePAT PAT → jobToken 交换，并补齐 uid / machineId
func (a *App) QoderExchangePAT(pat, region string) QoderExchangeResult {
	pat = strings.TrimSpace(pat)
	if !qoderTokenShapeOK(pat, "pt-") {
		return QoderExchangeResult{Error: "PAT 格式不正确：应为 pt- 开头的令牌"}
	}
	reg := NormalizeQoderRegion(region)
	reqBody, _ := json.Marshal(map[string]any{"personal_token": pat})
	code, body, err := a.qoderHTTP("POST", qoderOpenAPIBase(reg)+QoderOpenAPIExchangePath, qoderOpenAPIHeaders(), string(reqBody))
	if err != nil {
		return QoderExchangeResult{Error: "连不上 Qoder OpenAPI，请检查服务器网络"}
	}
	if code == 401 || code == 403 {
		return QoderExchangeResult{Error: "PAT 被拒绝（可能已吊销或填错）"}
	}
	if code < 200 || code >= 300 {
		return QoderExchangeResult{Error: "PAT 交换失败（上游 HTTP " + strconv.Itoa(code) + "）"}
	}
	var j map[string]any
	if json.Unmarshal([]byte(body), &j) != nil || j == nil {
		return QoderExchangeResult{Error: "PAT 交换没有返回 token（PAT 可能无效）"}
	}
	token := strings.TrimSpace(strOf(j, "token"))
	if token == "" {
		return QoderExchangeResult{Error: "PAT 交换没有返回 token（PAT 可能无效）"}
	}
	uid := a.qoderFetchUID(token, reg)
	if uid == "" {
		return QoderExchangeResult{Error: "无法读取 Qoder 账号信息（uid），PAT 可能已失效"}
	}
	return QoderExchangeResult{OK: true, Credential: &QoderCredential{
		Token:        token,
		RefreshToken: strings.TrimSpace(strOf(j, "refresh_token")),
		UID:          uid,
		MachineID:    QoderUUID4(),
		ExpiresAtMs:  qoderTokenExpiry(j),
		PAT:          pat,
		Region:       reg,
	}}
}

// qoderRefreshToken 用 refresh_token 换新 token；失败返回 nil
func (a *App) qoderRefreshToken(c *QoderCredential) *QoderCredential {
	rt := strings.TrimSpace(c.RefreshToken)
	if rt == "" {
		return nil
	}
	reqBody, _ := json.Marshal(map[string]any{"refresh_token": rt})
	code, body, err := a.qoderHTTP("POST", qoderOpenAPIBase(QoderRegion(c))+QoderOpenAPIRefreshPath, qoderOpenAPIHeaders(), string(reqBody))
	if err != nil || code < 200 || code >= 300 {
		return nil
	}
	var j map[string]any
	if json.Unmarshal([]byte(body), &j) != nil || j == nil {
		return nil
	}
	token := strings.TrimSpace(strOf(j, "token"))
	if token == "" {
		return nil
	}
	return &QoderCredential{
		Token:            token,
		RefreshToken:     firstNonEmptyStr(j, "refresh_token", "refreshToken"),
		UID:              c.UID,
		MachineID:        c.MachineID,
		ExpiresAtMs:      qoderTokenExpiry(j),
		PAT:              c.PAT,
		Region:           c.Region,
		OrganizationID:   c.OrganizationID,
		OrganizationTags: c.OrganizationTags,
		DataPolicyAgree:  c.DataPolicyAgree,
	}
}

// qoderRefreshAndPersist 续期并回写（Redis 短锁防并发轮换失效）；续期失败回落 PAT 重换
func (a *App) qoderRefreshAndPersist(c *QoderCredential, sourceKeyID int) *QoderCredential {
	if sourceKeyID <= 0 {
		return a.qoderRefreshToken(c)
	}
	lockKey := "qoder_refresh_lock:" + strconv.Itoa(sourceKeyID)
	locked, err := a.Redis.SetNX(lockKey, "1")
	if err != nil || !locked {
		return nil // 其它进程正在续期，本次用原 token
	}
	a.Redis.Expire(lockKey, qoderRefreshLockTTL)
	defer a.Redis.Del(lockKey)

	fresh := a.qoderRefreshToken(c)
	if fresh == nil && c.PAT != "" {
		if ex := a.QoderExchangePAT(c.PAT, c.Region); ex.OK {
			fresh = ex.Credential
			// 换 PAT 兜底时必须沿用原机器码，否则同一账号续期失败一次就换了设备。
			if m := strings.TrimSpace(c.MachineID); m != "" {
				fresh.MachineID = m
			} else {
				fresh.MachineID = qoderEffectiveMachineID(c)
			}
		}
	}
	if fresh == nil {
		return nil
	}
	if fresh.ExpiresAtMs <= 0 {
		fresh.ExpiresAtMs = nowMs() + 3600000
	}
	if enc, eerr := a.KeyEncrypt(QoderSerializeCredential(fresh)); eerr == nil {
		a.DB.Exec("UPDATE source_keys SET key_value = ? WHERE id = ?", enc, sourceKeyID)
	}
	return fresh
}

// QoderResolveCredential 取本次请求可用凭据（必要时先续期）
func (a *App) QoderResolveCredential(plainKey string, sourceKeyID int) *QoderCredential {
	c := QoderParseCredential(plainKey)
	if c == nil {
		return nil
	}
	if !QoderNeedsRefresh(c) {
		return c
	}
	if fresh := a.qoderRefreshAndPersist(c, sourceKeyID); fresh != nil {
		return fresh
	}
	return c
}

// QoderRegion 取凭据区域（默认 china）
func QoderRegion(c *QoderCredential) string {
	if c == nil {
		return "china"
	}
	return NormalizeQoderRegion(c.Region)
}

// qoderCOSYInputOf 把凭据映射成 COSY 签名输入
func qoderCOSYInputOf(c *QoderCredential) qoderCOSYInput {
	return qoderCOSYInput{
		UID:              strings.TrimSpace(c.UID),
		Token:            strings.TrimSpace(c.Token),
		MachineID:        qoderEffectiveMachineID(c),
		DataPolicyAgree:  c.DataPolicyAgree,
		OrganizationID:   strings.TrimSpace(c.OrganizationID),
		OrganizationTags: c.OrganizationTags,
	}
}

var _ = fmt.Sprintf
var _ = hex.EncodeToString
