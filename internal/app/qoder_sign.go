// Qoder（阿里 Qoder CN）反代协议（protocol=qoder）。
//
// 两套平面，别混：
//   - 推理平面 gateway.qoder.com.cn：COSY 签名 + Encode=1 请求体编码
//   - OpenAPI 平面 openapi.qoder.com.cn：PAT 交换 / token 刷新 / userinfo（普通 Bearer）
//
// COSY 鉴权头构造：
//  1. 临时 AES key = uuid 去横线取前 16 字符，同时作 key 与 iv
//  2. info = base64(AES-128-CBC(userInfo JSON))
//  3. cosyKey = base64(RSA-PKCS1v15(aesKey))，用内置公开 RSA 公钥
//  4. payloadB64 = base64({version,requestId,info,cosyVersion,ideVersion})
//  5. sig = md5(payloadB64 + "\n" + cosyKey + "\n" + ts + "\n" + body + "\n" + sigPath)
//
// sigPath = pathname 去掉前导 /algo，**不含 query**（错了会 401，不是 404）。
//
// Encode=1 请求体：标准 base64 → 自定义字母表重映射 → 三段块旋转。
//
// 对齐 PHP common/qoder-{auth,sign,token,upstream,stream,catalog}.php。
// 安全：本文件只做纯计算，token 仅在内存中参与加密，不写日志。
package app

import (
	"encoding/json"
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
	// QoderCosyVersion 网关平面的 Cosy-Version（落后会被裁剪模型列表）
	QoderCosyVersion = "1.1.38"
	// QoderOpenAPIVersion OpenAPI 平面的版本线（与网关不同）
	QoderOpenAPIVersion = "1.0.1"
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
