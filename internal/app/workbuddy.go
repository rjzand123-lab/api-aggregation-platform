// WorkBuddy 反代协议（protocol=workbuddy）。
//
// WorkBuddy 上游是 OpenAI 方言（/v2/chat/completions，标准 SSE），与普通 OpenAI 源的
// 唯一差别是鉴权不是单个 Bearer，而是一整套官方客户端身份头 —— 缺任何一个都可能被
// 上游按「非官方客户端」拒绝。
//
// 对齐 PHP common/workbuddy-{upstream,auth,refresh}.php。以下每一条都是实测约束：
//   - 强制 stream=true：上游只走 SSE
//   - role=developer → system：上游拒绝 developer 角色（国区 400/11128）
//   - 抹掉 "DeepSeek Harness" 指纹：上游抽样拦截该字样
//   - 国际版（workbuddy.ai）首条必须是 system，否则 400/11128
//     「first message is not system prompt」
//   - 国际版还要求 X-Conversation-* 会话头四件套，缺则 400/11128
//   - 设备标识按 uid 派生（一台设备一个账号），绝不发半对
package app

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"
)

// WorkBuddy 常量
const (
	// 官方客户端 UA（上游会校验，缺失/异常可能被拒）
	workbuddyClientUA = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 " +
		"(KHTML, like Gecko) WorkBuddy/5.7.0 Chrome/128.0.0.0 Electron/32.0.0 Safari/537.36"
	// 官方桌面客户端版本号
	workbuddyClientVersion = "5.7.6"
	// 提前刷新阈值：距过期不足该秒数即刷新（30 天有效期，提前 1 天足够）
	workbuddyRefreshAhead = 86400
	// 派生命名空间：与插件同值，便于两套实现互相校对
	relayDeviceNamespace = "aiapi-relay/device/v1"
	relayDeviceFile      = "relay-device.json"
)

// WorkBuddyCred 凭据结构
type WorkBuddyCred struct {
	AccessToken  string `json:"accessToken"`
	RefreshToken string `json:"refreshToken"`
	UID          string `json:"uid"`
	Domain       string `json:"domain"`
	EnterpriseID string `json:"enterpriseId"`
	ExpiresAtMs  int64  `json:"expiresAtMs"`

	// ExpiresString 兼容某些快照把 expiresAt 存成字符串
	ExpiresString string `json:"-"`
}

// WorkBuddyParseCredential 解析源密钥明文为凭据
//
// 兼容两种输入：完整 JSON（含 refreshToken 才能自动续期）、裸 accessToken 字符串。
func WorkBuddyParseCredential(plain string) *WorkBuddyCred {
	s := strings.TrimSpace(plain)
	if s == "" {
		return nil
	}
	// 裸 token（JWT 形如 xxx.yyy.zzz）：直接当 accessToken
	if !strings.HasPrefix(s, "{") {
		return &WorkBuddyCred{AccessToken: s}
	}
	var c WorkBuddyCred
	if err := json.Unmarshal([]byte(s), &c); err != nil {
		return nil
	}
	if c.AccessToken == "" {
		// 某些快照用嵌套结构
		var alt map[string]any
		if json.Unmarshal([]byte(s), &alt) == nil {
			if v, ok := alt["access_token"].(string); ok && v != "" {
				c.AccessToken = v
			}
			if v, ok := alt["refresh_token"].(string); ok && v != "" {
				c.RefreshToken = v
			}
		}
	}
	if c.AccessToken == "" {
		return nil
	}
	return &c
}

// WorkBuddySerializeCredential 凭据序列化回 JSON（写库用）
func WorkBuddySerializeCredential(c *WorkBuddyCred) string {
	b, _ := json.Marshal(map[string]any{
		"accessToken":  c.AccessToken,
		"refreshToken": c.RefreshToken,
		"uid":          c.UID,
		"domain":       c.Domain,
		"enterpriseId": c.EnterpriseID,
		"expiresAtMs":  c.ExpiresAtMs,
	})
	return string(b)
}

// WorkBuddyNeedsRefresh 是否需要在本次请求前刷新
//
// 无 expiresAtMs 时不主动刷新——无从判断，交给 401 兜底路径，避免每次请求都白打一次刷新接口。
func WorkBuddyNeedsRefresh(c *WorkBuddyCred) bool {
	if c == nil || c.RefreshToken == "" {
		return false
	}
	if c.ExpiresAtMs <= 0 {
		return false
	}
	return (c.ExpiresAtMs / 1000) - time.Now().Unix() < workbuddyRefreshAhead
}

// WorkBuddyChatBase 上游 chat 基址（国际版与国区是两个独立域名）
func WorkBuddyChatBase(domain string) string {
	if strings.Contains(strings.ToLower(strings.TrimSpace(domain)), "workbuddy.ai") {
		return "https://www.workbuddy.ai"
	}
	return "https://copilot.tencent.com"
}

// WorkBuddyRegion 区域判定：workbuddy.ai 系为国际版，其余（含空）为国区
func WorkBuddyRegion(domain string) string {
	d := strings.ToLower(strings.TrimSpace(domain))
	if d == "workbuddy.ai" || strings.HasSuffix(d, ".workbuddy.ai") || d == "www.workbuddy.ai" {
		return "global"
	}
	return "cn"
}

// WorkBuddyOrigin Origin/Referer 基址（与 chat 基址不同：国区用 codebuddy.cn）
func WorkBuddyOrigin(domain string) string {
	if strings.Contains(strings.ToLower(strings.TrimSpace(domain)), "workbuddy.ai") {
		return "https://www.workbuddy.ai"
	}
	return "https://www.codebuddy.cn"
}

// ---------------------------------------------------------------- 设备身份

var (
	deviceSaltOnce sync.Once
	deviceSaltVal  string
)

// relayDevicePath 盐文件路径
func (a *App) relayDevicePath() string {
	return filepath.Join(a.Cfg.RuntimeDir, relayDeviceFile)
}

// relayDeviceSalt 读取本机设备盐；不存在时生成一次并落盘
//
// 读不到/写不了时返回空串 —— 调用方据此整组不发设备头，
// 绝不现场造临时盐（每次请求都换设备号比不发更容易被判定异常）。
func (a *App) relayDeviceSalt() string {
	deviceSaltOnce.Do(func() {
		path := a.relayDevicePath()
		read := func(p string) string {
			raw, err := os.ReadFile(p)
			if err != nil {
				return ""
			}
			var doc struct {
				Salt string `json:"salt"`
			}
			if json.Unmarshal(raw, &doc) != nil {
				return ""
			}
			if matched, _ := regexp.MatchString(`^[0-9a-f]{64}$`, doc.Salt); matched {
				return doc.Salt
			}
			return ""
		}

		salt := read(path)
		if salt == "" {
			// 并发首启：抢不到锁的一方等对方写完再读
			dir := filepath.Dir(path)
			if err := os.MkdirAll(dir, 0755); err == nil {
				lockPath := path + ".lock"
				lock, lerr := os.OpenFile(lockPath, os.O_CREATE|os.O_RDWR, 0600)
				if lerr == nil {
					defer lock.Close()
					// 简化：先双检再写。flock 在 Go 里需 syscall，这里用「写入前再读一次」降低竞态概率；
					// 单实例部署下并发首启本就罕见，且盐一旦写定就不再变，最坏是多写一次同值文件。
					if s2 := read(path); s2 != "" {
						salt = s2
					} else {
						b := make([]byte, 32)
						if _, rerr := rand.Read(b); rerr == nil {
							salt = hex.EncodeToString(b)
							doc := fmt.Sprintf(`{"version":1,"salt":"%s","createdAt":"%s"}`+"\n",
								salt, time.Now().Format(time.RFC3339))
							os.WriteFile(path, []byte(doc), 0600)
						}
					}
				}
			}
		}
		deviceSaltVal = salt
	})
	return deviceSaltVal
}

// relayDeviceDigest 按 账号 + 用途 派生十六进制摘要（同一账号同一用途恒定）
func (a *App) relayDeviceDigest(purpose, accountKey string) string {
	accountKey = strings.TrimSpace(accountKey)
	salt := a.relayDeviceSalt()
	if accountKey == "" || salt == "" {
		return ""
	}
	return sha256Hex(relayDeviceNamespace + "\x00" + salt + "\x00" + purpose + "\x00" + accountKey)
}

// relayDeviceWorkBuddy WorkBuddy 设备头：36 位小写十六进制
func (a *App) relayDeviceWorkBuddy(accountKey string) (machine, session string) {
	m := a.relayDeviceDigest("machine", accountKey)
	s := a.relayDeviceDigest("session", accountKey)
	if m == "" || s == "" {
		return "", ""
	}
	return m[:36], s[:36]
}

func sha256Hex(s string) string {
	sum := sha256Sum([]byte(s))
	return hex.EncodeToString(sum)
}

// ---------------------------------------------------------------- 请求组装

// WorkBuddyHeaders 构造 WorkBuddy 上游请求头
func (a *App) WorkBuddyHeaders(cred *WorkBuddyCred, upstreamKey string) []HeaderKV {
	token := ""
	uid := ""
	domain := ""
	enterprise := ""
	if cred != nil {
		token = cred.AccessToken
		uid = cred.UID
		domain = cred.Domain
		enterprise = cred.EnterpriseID
	}
	if token == "" {
		token = strings.TrimSpace(upstreamKey)
	}
	origin := WorkBuddyOrigin(domain)

	headers := []HeaderKV{
		{"Accept", "application/json, text/plain, */*"},
		{"Content-Type", "application/json"},
		{"X-Requested-With", "XMLHttpRequest"},
		{"Origin", origin},
		{"Referer", origin + "/"},
		{"User-Agent", workbuddyClientUA},
		// 官方桌面客户端的身份块（上游据此判定请求来源）
		{"X-Product", "SaaS"},
		{"X-IDE-Type", "WorkBuddy"},
		{"X-IDE-Name", "WorkBuddy"},
		{"X-Private-Data", "true"},
		{"x-codebuddy-request", "1"},
		{"X-Agent-Intent", "craft"},
		{"X-Agent-Purpose", "conversation"},
		{"Authorization", "Bearer " + token},
	}

	// 设备身份：按 uid 派生本账号专属的机器/会话 ID；整组发或整组不发
	if machine, session := a.relayDeviceWorkBuddy(uid); machine != "" && session != "" {
		headers = append(headers,
			HeaderKV{"X-Machine-ID", machine},
			HeaderKV{"X-Session-ID", session})
	}

	// uid / enterprise / domain 缺失时按官方约定发 X-No-* 标记，而不是留空
	if uid != "" {
		headers = append(headers, HeaderKV{"X-User-Id", uid})
	} else {
		headers = append(headers, HeaderKV{"X-No-User-Id", "1"})
	}
	if enterprise != "" {
		headers = append(headers, HeaderKV{"X-Enterprise-Id", enterprise})
	} else {
		headers = append(headers, HeaderKV{"X-No-Enterprise-Id", "1"})
	}
	if domain != "" {
		headers = append(headers, HeaderKV{"X-Domain", domain})
	} else {
		headers = append(headers, HeaderKV{"X-No-Department-Info", "1"})
	}
	headers = append(headers, HeaderKV{"X-IDE-Version", workbuddyClientVersion})

	// 国际版网关抽样校验会话头：缺 X-Conversation-* 直接 400/11128
	if WorkBuddyRegion(domain) == "global" {
		for _, hk := range []string{
			"X-Conversation-ID", "X-Conversation-Request-ID",
			"X-Conversation-Message-ID", "X-Root-Request-ID",
		} {
			headers = append(headers, HeaderKV{hk, uuid4()})
		}
	}
	return headers
}

// WorkBuddyPrepareBody 修正请求体以适配 WorkBuddy 上游
//
// 四处改写（与 DSH 插件 prepareChatBody 对齐）：
//  1. 强制 stream=true —— 上游只走 SSE
//  2. role=developer → system
//  3. 抹掉系统提示里的 "DeepSeek Harness" 字样
//  4. 国际版补首条 system（必须在 developer→system 改写之后判断）
func (a *App) WorkBuddyPrepareBody(body map[string]any, domain string) map[string]any {
	out := copyMap(body)
	out["stream"] = true

	msgs, ok := out["messages"].([]any)
	if !ok {
		return out
	}
	for i, m := range msgs {
		mm, ok := m.(map[string]any)
		if !ok {
			continue
		}
		if role, _ := mm["role"].(string); role == "developer" {
			mm["role"] = "system"
		}
		if content, ok := mm["content"].(string); ok {
			mm["content"] = workbuddyStripFingerprint(content)
		}
		msgs[i] = mm
	}
	// 国际版：首条必须是 system
	if WorkBuddyRegion(domain) == "global" {
		firstRole := ""
		if len(msgs) > 0 {
			if fm, ok := msgs[0].(map[string]any); ok {
				firstRole, _ = fm["role"].(string)
			}
		}
		if firstRole != "system" {
			msgs = append([]any{map[string]any{
				"role":    "system",
				"content": "You are a helpful assistant.",
			}}, msgs...)
		}
	}
	out["messages"] = msgs
	return out
}

var reDeepSeekHarness = regexp.MustCompile(`(?i)\bDeepSeek\s+Harness\b`)

// workbuddyStripFingerprint 移除 "DeepSeek Harness" 指纹
func workbuddyStripFingerprint(text string) string {
	if text == "" || !strings.Contains(strings.ToLower(text), "deepseek") {
		return text
	}
	return reDeepSeekHarness.ReplaceAllString(text, "AI coding agent")
}

// uuid4 生成 RFC4122 v4 UUID（会话头用，无需密码学强度）
func uuid4() string {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return "00000000-0000-4000-8000-000000000000"
	}
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}

// WorkBuddyResolveCredential 取本次请求可用的凭据（必要时先刷新）
func (a *App) WorkBuddyResolveCredential(plainKey string, sourceKeyID int) *WorkBuddyCred {
	cred := WorkBuddyParseCredential(plainKey)
	if cred == nil {
		return nil
	}
	if !WorkBuddyNeedsRefresh(cred) {
		return cred
	}
	return a.WorkBuddyRefresh(cred, sourceKeyID)
}
