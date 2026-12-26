// Qoder 请求体编码（Encode=1）与 COSY 认证签名（protocol=qoder）。
// body 标准 base64 后按自定义字母表重映射并三段轮转；鉴权头 = RSA 加密临时
// 对称 key + 对称加密用户身份 + MD5 签名，拼成 Bearer COSY.<payloadB64>.<sig>。
// 纯计算与头构造，不发起网络请求。
package app

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/md5"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const (
	// qoderEncAlphabet 自定义 Base64 字母表（Encode=1）
	qoderEncAlphabet = "_doRTgHZBKcGVjlvpC,@aFSx#DPuNJme&i*MzLOEn)sUrthbf%Y^w.(kIQyXqWA!"
	// qoderStdAlphabet 标准 Base64 字母表
	qoderStdAlphabet = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789+/"
)

// QoderRSAPublicKey 官方 COSY 鉴权内置 RSA 公钥（公开材料）
const QoderRSAPublicKey = `-----BEGIN PUBLIC KEY-----
MIGfMA0GCSqGSIb3DQEBAQUAA4GNADCBiQKBgQDA8iMH5c02LilrsERw9t6Pv5Nc
4k6Pz1EaDicBMpdpxKduSZu5OANqUq8er4GM95omAGIOPOh+Nx0spthYA2BqGz+l
6HRkPJ7S236FZz73In/KVuLnwI8JJ2CbuJap8kvheCCZpmAWpb/cPx/3Vr/J6I17
XcW+ML9FoCI6AOvOzwIDAQAB
-----END PUBLIC KEY-----`

// QoderObjectEncode 把 JSON 明文编码成 Encode=1 的请求体字节。
//
// 算法：标准 base64 → 逐字符映射到自定义字母表（`=` → `$`）→
// 把整串切成尾段[n-a,n]、中段[a,n-a]、首段[0,a] 三段并重排。
func QoderObjectEncode(plain string) string {
	std := base64.StdEncoding.EncodeToString([]byte(plain))
	n := len(std)
	a := n / 3
	var table [256]byte
	for i := 0; i < 64; i++ {
		table[qoderStdAlphabet[i]] = qoderEncAlphabet[i]
	}
	table['='] = '$'
	out := make([]byte, 0, n)
	write := func(from, to int) {
		for i := from; i < to; i++ {
			out = append(out, table[std[i]])
		}
	}
	write(n-a, n)
	write(a, n-a)
	write(0, a)
	return string(out)
}

// QoderObjectDecode 还原 Encode=1 编码，失败返回 (空, false)
func QoderObjectDecode(encoded string) (string, bool) {
	n := len(encoded)
	a := n / 3
	reordered := encoded[n-a:] + encoded[a:n-a] + encoded[:a]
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

// qoderCOSYInput 签名所需的账户身份字段
type qoderCOSYInput struct {
	UID              string
	Token            string
	MachineID        string
	DataPolicyAgree  bool
	OrganizationID   string
	OrganizationTags []string
}

// QoderSignPath 签名路径：pathname 去掉前导 /algo，不含 query
func QoderSignPath(rawURL string) string {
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

// qoderMachineOS 机器平台串
func qoderMachineOS() string { return "x86_64_linux" }

// qoderMachineIDForUID 按账号派生稳定机器码（凭据缺 machineId 时的兜底）
//
// 不能每次随机生成：同一账号每次请求换机器码会被上游判成新设备，
// 也不能所有账号共用同一个值。这里按 uid 派生 UUID 形状的固定机器码。
func qoderMachineIDForUID(uid string) string {
	uid = strings.TrimSpace(uid)
	if uid == "" {
		return ""
	}
	sum := sha256.Sum256([]byte("qoder-machine\x00" + uid))
	b := make([]byte, 16)
	copy(b, sum[:16])
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return formatUUID(b)
}

// qoderEffectiveMachineID 该凭据实际使用的机器码：凭据自带优先，缺了按 uid 派生
func qoderEffectiveMachineID(c *QoderCredential) string {
	if c == nil {
		return ""
	}
	if m := strings.TrimSpace(c.MachineID); m != "" {
		return m
	}
	return qoderMachineIDForUID(c.UID)
}

// qoderMachineHostname 按机器码派生主机名，避免同服务器多账号共享 os.Hostname()
func qoderMachineHostname(machineID string) string {
	m := strings.TrimSpace(machineID)
	if m == "" {
		return ""
	}
	sum := sha256.Sum256([]byte("qoder-host\x00" + m))
	return "QODER-" + strings.ToUpper(hex.EncodeToString(sum[:6]))
}

// qoderSymEncrypt 上游协议要求的对称加密 + base64（key 同时作 IV）
func qoderSymEncrypt(plain, key string) (string, error) {
	block, err := aes.NewCipher([]byte(key))
	if err != nil {
		return "", err
	}
	padLen := aes.BlockSize - len(plain)%aes.BlockSize
	padded := make([]byte, len(plain)+padLen)
	copy(padded, plain)
	for i := len(plain); i < len(padded); i++ {
		padded[i] = byte(padLen)
	}
	out := make([]byte, len(padded))
	cipher.NewCBCEncrypter(block, []byte(key)).CryptBlocks(out, padded)
	return base64.StdEncoding.EncodeToString(out), nil
}

// qoderRSAPublicKey 懒解析内置公钥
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

// QoderCOSYHeaders 构造 COSY 鉴权头（body 为最终发出的字节，GET 传 nil）
func QoderCOSYHeaders(body []byte, rawURL string, in qoderCOSYInput) ([]HeaderKV, error) {
	if strings.TrimSpace(in.UID) == "" || strings.TrimSpace(in.Token) == "" {
		return nil, fmt.Errorf("qoder 凭据缺少 uid/token")
	}
	machineID := strings.TrimSpace(in.MachineID)
	if machineID == "" {
		machineID = qoderMachineIDForUID(in.UID)
	}
	// 临时对称 key：随机 UUID 去横线取前 16 字符，同时作为 key 与 IV
	uuid := QoderUUID4()
	symKey := strings.ReplaceAll(uuid, "-", "")[:16]

	tags := in.OrganizationTags
	if tags == nil {
		tags = []string{}
	}
	userInfo, err := json.Marshal(map[string]any{
		"uid":                  in.UID,
		"security_oauth_token": in.Token,
		"organization_id":      strings.TrimSpace(in.OrganizationID),
		"organization_tags":    tags,
		"data_policy_agreed":   in.DataPolicyAgree,
	})
	if err != nil {
		return nil, err
	}
	infoB64, err := qoderSymEncrypt(string(userInfo), symKey)
	if err != nil {
		return nil, err
	}
	pub, err := qoderRSAPublicKey()
	if err != nil {
		return nil, err
	}
	encKey, err := rsa.EncryptPKCS1v15(rand.Reader, pub, []byte(symKey))
	if err != nil {
		return nil, err
	}
	cosyKey := base64.StdEncoding.EncodeToString(encKey)

	ts := strconv.FormatInt(time.Now().Unix(), 10)
	payloadJSON, err := json.Marshal(map[string]any{
		"version":     "v1",
		"requestId":   uuid,
		"info":        infoB64,
		"cosyVersion": QoderCosyVersion,
		"ideVersion":  "",
	})
	if err != nil {
		return nil, err
	}
	payloadB64 := base64.StdEncoding.EncodeToString(payloadJSON)
	sigPath := QoderSignPath(rawURL)
	sigInput := payloadB64 + "\n" + cosyKey + "\n" + ts + "\n" + string(body) + "\n" + sigPath
	sum := md5.Sum([]byte(sigInput))
	sig := hex.EncodeToString(sum[:])

	isChat := sigPath == "/api/v2/service/pro/sse/agent_chat_generation"
	headers := []HeaderKV{
		{"Authorization", "Bearer COSY." + payloadB64 + "." + sig},
		{"Cosy-Key", cosyKey},
		{"Cosy-User", in.UID},
		{"Cosy-Date", ts},
		{"Cosy-Version", QoderCosyVersion},
		{"Cosy-Machineid", machineID},
		{"Cosy-Machineos", qoderMachineOS()},
		{"Cosy-Clienttype", QoderClientType},
		{"Cosy-Business-Product", QoderBusinessProduct},
		{"Cosy-Business-Type", "agent"},
		{"Cosy-Scene", QoderScene},
		{"Cosy-Data-Policy", "disagree"},
		{"Login-Version", QoderLoginVersion},
	}
	if isChat {
		if host := qoderMachineHostname(machineID); host != "" {
			headers = append(headers, HeaderKV{"Cosy-MachineHostname", host})
		}
	} else {
		headers = append(headers,
			HeaderKV{"Cosy-Machinetoken", machineID},
			HeaderKV{"Cosy-Machinetype", QoderMachineType},
			HeaderKV{"Cosy-Clientip", machineID},
		)
	}
	if org := strings.TrimSpace(in.OrganizationID); org != "" {
		headers = append(headers, HeaderKV{"Cosy-Organization-Id", org})
	}
	if len(in.OrganizationTags) > 0 {
		headers = append(headers, HeaderKV{"Cosy-Organization-Tags", strings.Join(in.OrganizationTags, ",")})
	}
	return headers, nil
}
