// Qoder（阿里 Qoder CN）反代协议（protocol=qoder）。
// 详细决策记录已移入知识库与提交说明。
package app

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/md5"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"
)

const (
	// QoderRefreshAheadMs 提前续期阈值：token 24h 有效，提前 5 分钟换
	QoderRefreshAheadMs = 300000
	// QoderGateway 推理平面网关（COSY 签名 + Encode=1）
	QoderGateway = "https://gateway.qoder.com.cn"
	// QoderOpenAPI OpenAPI 平面（PAT 交换 / token 刷新 / userinfo）
	QoderOpenAPI = "https://openapi.qoder.com.cn"
	// QoderCosyVersion 网关平面的 Cosy-Version（与当前 Qoder 客户端 1.2.1 对齐）
	QoderCosyVersion = "1.2.1"
	// QoderOpenAPIVersion OpenAPI 平面的版本线（与客户端插件一致）
	QoderOpenAPIVersion = "1.2.1"
	// QoderCosyClientType 网关平面客户端类型
	QoderCosyClientType = "5"
	// QoderOpenAPIClientType OpenAPI 平面客户端类型
	QoderOpenAPIClientType = "5"
	// QoderCosyDataPolicy 数据策略头
	QoderCosyDataPolicy = "disagree"
	// QoderChatPath 对话路径（含固定 query）
	QoderChatPath = "/algo/api/v2/service/pro/sse/agent_chat_generation?FetchKeys=llm_model_result&AgentId=agent_common&Encode=1"
	// QoderModelPath 模型目录路径
	QoderModelPath = "/algo/api/v2/model/list?Encode=1"
	// QoderSessionType 会话类型
	QoderSessionType = "qoderclicn"
	// qoderRefreshLockTTL 续期并发锁 TTL（秒）
	qoderRefreshLockTTL = 20
)

// QoderRSAPublicKey COSY 内置 RSA 公钥（公开材料，来自官方客户端；用于加密临时 AES key）
const QoderRSAPublicKey = `-----BEGIN PUBLIC KEY-----
MIGfMA0GCSqGSIb3DQEBAQUAA4GNADCBiQKBgQDA8iMH5c02LilrsERw9t6Pv5Nc
4k6Pz1EaDicBMpdpxKduSZu5OANqUq8er4GM95omAGIOPOh+Nx0spthYA2BqGz+l
6HRkPJ7S236FZz73In/KVuLnwI8JJ2CbuJap8kvheCCZpmAWpb/cPx/3Vr/J6I17
XcW+ML9FoCI6AOvOzwIDAQAB
-----END PUBLIC KEY-----`

// qoderEncAlphabet Encode=1 自定义 base64 字母表
const qoderEncAlphabet = "_doRTgHZBKcGVjlvpC,@aFSx#DPuNJme&i*MzLOEn)sUrthbf%Y^w.(kIQyXqWA!"
const qoderStdAlphabet = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789+/"

// QoderCredential 凭据结构
type QoderCredential struct {
	Token        string
	RefreshToken string
	UID          string
	MachineID    string
	ExpiresAtMs  int64
	PAT          string
	Region       string // china（默认）/ global
}

// qoderValidatePAT PAT 形状校验：pt- 前缀，仅字母数字下划线与连字符
func qoderValidatePAT(pat string) bool {
	if len(pat) < 9 || len(pat) > 203 || !strings.HasPrefix(pat, "pt-") {
		return false
	}
	for i := 3; i < len(pat); i++ {
		c := pat[i]
		ok := c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '_' || c == '-'
		if !ok {
			return false
		}
	}
	return true
}

// qoderBareTokenOK 裸 jt- token 形状校验
func qoderBareTokenOK(s string) bool {
	if len(s) < 9 || len(s) > 203 || !strings.HasPrefix(s, "jt-") {
		return false
	}
	for i := 3; i < len(s); i++ {
		c := s[i]
		ok := c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '_' || c == '-'
		if !ok {
			return false
		}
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
		if !qoderBareTokenOK(plain) {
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
	return &QoderCredential{
		Token:        token,
		RefreshToken: strings.TrimSpace(strOf(j, "refreshToken")),
		UID:          strings.TrimSpace(strOf(j, "uid")),
		MachineID:    strings.TrimSpace(strOf(j, "machineId")),
		ExpiresAtMs:  int64(firstInt(j, "expiresAtMs")),
		PAT:          strings.TrimSpace(strOf(j, "pat")),
		Region:       NormalizeQoderRegion(strOf(j, "region")),
	}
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

// ---- 合并自 qoder_sign_part2.go ----

// 本文件由 qoder_sign.go 按职责拆分而来（原文件超 200 行硬上限）。

// QoderNeedsRefresh 距过期不足阈值（或有效期未知）时判定需要续期
func QoderNeedsRefresh(c *QoderCredential) bool {
	if c == nil || c.ExpiresAtMs <= 0 {
		return false
	}
	return c.ExpiresAtMs-nowMs() < QoderRefreshAheadMs
}

// QoderUUID4 生成 RFC4122 v4 UUID（COSY 的 requestId / machineId / aesKey 都用它）
func QoderUUID4() string {
	var b [16]byte
	if _, err := randRead(b[:]); err != nil {
		return ""
	}
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	h := hex.EncodeToString(b[:])
	return h[0:8] + "-" + h[8:12] + "-" + h[12:16] + "-" + h[16:20] + "-" + h[20:32]
}

// QoderSigPath 签名路径：pathname 去掉前导 /algo，不含 query
func QoderSigPath(rawURL string) string {
	u, err := url.Parse(rawURL)
	if err != nil {
		return ""
	}
	p := u.Path
	if strings.HasPrefix(p, "/algo") {
		return p[5:]
	}
	return p
}

// QoderMachineOS 机器平台串（SDK 按 arch/os 拼，照抄）
func QoderMachineOS() string { return "x86_64_linux" }

// QoderEncodeBody Encode=1 请求体编码：标准 base64 → 字母表重映射 → 三段块旋转。
//
// 返回值直接作为请求体字节（参与签名与 Bodyhash）。
func QoderEncodeBody(plain string) string {
	std := base64.StdEncoding.EncodeToString([]byte(plain))
	n := len(std)
	a := n / 3

	// 字母表映射表
	var table [256]byte
	for i := 0; i < 64; i++ {
		table[qoderStdAlphabet[i]] = qoderEncAlphabet[i]
	}
	table['='] = '$'

	var sb strings.Builder
	sb.Grow(n)
	// 尾段：std[n-a : n]
	for i := n - a; i < n; i++ {
		sb.WriteByte(table[std[i]])
	}
	// 中段：std[a : n-a]
	for i := a; i < n-a; i++ {
		sb.WriteByte(table[std[i]])
	}
	// 首段：std[0 : a]
	for i := 0; i < a; i++ {
		sb.WriteByte(table[std[i]])
	}
	return sb.String()
}

// QoderDecodeBody 逆向 Encode=1 编码，用于还原已发出的请求体（排队重试复用身份）。
func QoderDecodeBody(encoded string) (string, bool) {
	n := len(encoded)
	edge := n / 3
	reordered := encoded[n-edge:] + encoded[edge:n-edge] + encoded[:edge]
	var table [256]byte
	for i := 0; i < 64; i++ {
		table[qoderEncAlphabet[i]] = qoderStdAlphabet[i]
	}
	table['$'] = '='
	out := make([]byte, n)
	for i := 0; i < n; i++ {
		out[i] = table[reordered[i]]
	}
	raw, err := base64.StdEncoding.DecodeString(string(out))
	if err != nil || !json.Valid(raw) {
		return "", false
	}
	return string(raw), true
}

// QoderEncryptIdentity 加密身份块：AES-128-CBC(userInfo) + RSA(aesKey)
//
// 返回 (infoB64, cosyKeyB64)。
func QoderEncryptIdentity(uid, token string) (string, string, error) {
	uuid := QoderUUID4()
	if uuid == "" {
		return "", "", fmt.Errorf("qoder 生成 UUID 失败")
	}
	// 临时 AES key：uuid 去横线取前 16 字符，同时作为 key 与 iv（与官方客户端一致）
	aesKey := strings.ReplaceAll(uuid, "-", "")[:16]

	userInfo, err := json.Marshal(map[string]any{
		"uid":                  uid,
		"security_oauth_token": token,
	})
	if err != nil {
		return "", "", err
	}
	block, err := aes.NewCipher([]byte(aesKey))
	if err != nil {
		return "", "", err
	}
	// PKCS7 填充
	padLen := aes.BlockSize - len(userInfo)%aes.BlockSize
	padded := make([]byte, len(userInfo)+padLen)
	copy(padded, userInfo)
	for i := len(userInfo); i < len(padded); i++ {
		padded[i] = byte(padLen)
	}
	infoRaw := make([]byte, len(padded))
	cipher.NewCBCEncrypter(block, []byte(aesKey)).CryptBlocks(infoRaw, padded)

	pub, err := qoderRSAPublicKey()
	if err != nil {
		return "", "", err
	}
	enc, err := rsa.EncryptPKCS1v15(rand.Reader, pub, []byte(aesKey))
	if err != nil {
		return "", "", err
	}
	return base64.StdEncoding.EncodeToString(infoRaw), base64.StdEncoding.EncodeToString(enc), nil
}

// qoderRSAPublicKey 解析内置公钥（懒解析，避免每次请求都 PEM 解码）
func qoderRSAPublicKey() (*rsa.PublicKey, error) {
	block, _ := pem.Decode([]byte(QoderRSAPublicKey))
	if block == nil {
		return nil, fmt.Errorf("qoder 公钥解析失败")
	}
	key, err := x509.ParsePKIXPublicKey(block.Bytes)
	if err != nil {
		return nil, fmt.Errorf("qoder 公钥解析失败: %w", err)
	}
	pub, ok := key.(*rsa.PublicKey)
	if !ok {
		return nil, fmt.Errorf("qoder 公钥类型不是 RSA")
	}
	return pub, nil
}

// ---- 合并自 qoder_sign_part3.go ----

// 本文件由 qoder_sign.go 按职责拆分而来（原文件超 200 行硬上限）。

// QoderCosyHeaders 构造 COSY 鉴权头
//
// body 是最终要发出去的字节（已 Encode 的那份；GET 传空串）。
func QoderCosyHeaders(body []byte, rawURL string, c *QoderCredential) ([]HeaderKV, error) {
	uid := strings.TrimSpace(c.UID)
	token := strings.TrimSpace(c.Token)
	if uid == "" || token == "" {
		return nil, fmt.Errorf("qoder 凭据缺少 uid/token")
	}
	info, cosyKey, err := QoderEncryptIdentity(uid, token)
	if err != nil {
		return nil, err
	}
	ts := strconv.FormatInt(time.Now().Unix(), 10)
	payloadJSON, err := json.Marshal(map[string]any{
		"version":     "v1",
		"requestId":   QoderUUID4(),
		"info":        info,
		"cosyVersion": QoderCosyVersion,
		"ideVersion":  "",
	})
	if err != nil {
		return nil, err
	}
	payloadB64 := base64.StdEncoding.EncodeToString(payloadJSON)
	sigPath := QoderSigPath(rawURL)
	sigInput := payloadB64 + "\n" + cosyKey + "\n" + ts + "\n" + string(body) + "\n" + sigPath
	sum := md5.Sum([]byte(sigInput))
	sig := hex.EncodeToString(sum[:])

	machineID := strings.TrimSpace(c.MachineID)
	if machineID == "" {
		machineID = QoderUUID4()
	}
	isModelRequest := sigPath == "/api/v2/service/pro/sse/agent_chat_generation"
	hostname, _ := os.Hostname()
	hostname = strings.TrimSpace(hostname)

	headers := []HeaderKV{
		{"Authorization", "Bearer COSY." + payloadB64 + "." + sig},
		{"Cosy-Key", cosyKey},
		{"Cosy-User", uid},
		{"Cosy-Date", ts},
		{"Cosy-Version", QoderCosyVersion},
		{"Cosy-Machineid", machineID},
		{"Cosy-Machinetoken", machineID},
		{"Cosy-Machinetype", "5"},
		{"Cosy-Machineos", QoderMachineOS()},
		{"Cosy-Clienttype", QoderCosyClientType},
		{"Cosy-Business-Product", "cli"},
		{"Cosy-Business-Type", "agent"},
		{"Cosy-Scene", "assistant"},
		{"Cosy-Data-Policy", QoderCosyDataPolicy},
		{"Login-Version", "v2"},
	}
	if isModelRequest && hostname != "" {
		headers = append(headers, HeaderKV{"Cosy-MachineHostname", hostname})
	}
	if !isModelRequest {
		headers = append(headers, HeaderKV{"Cosy-Clientip", machineID})
	}
	return headers, nil
}
