// WorkBuddy 反代协议（protocol=workbuddy）。
// 详细决策记录已移入知识库与提交说明。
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
		"(KHTML, like Gecko) WorkBuddy/5.8.3 Chrome/128.0.0.0 Electron/32.0.0 Safari/537.36"
	// 官方桌面客户端版本号（2026-12-19 对齐 dsh-connect-workbuddy 当前自报值）
	workbuddyClientVersion = "5.8.3"
	// 读模型目录专用的客户端身份：与插件 dsh-connect-workbuddy 国区 PRODUCT_UA 一致。
	// 上游按 UA 区分返回哪份目录，桌面 UA 那份没有 v4.1 等模型。
	workbuddyCatalogUA = "WorkBuddy/5.8.3 WorkBuddy/5.8.3 CLI/2.161.0"
	// 归属头里的客户端自称。
	//
	// 与插件 dsh-connect-workbuddy 的 balanced 档一致：X-Product / X-IDE-Name /
	// X-IDE-Type 三者**同值**。此前这里是 X-Product: SaaS + X-IDE-*: WorkBuddy，
	// 三个"自称"互不相同 —— 而官方客户端与两个插件都把三者对齐成同一个名字。
	workbuddyAttributionName = "WorkBuddy"
	// 提前刷新阈值：距过期不足该秒数即刷新（30 天有效期，提前 1 天足够）
	workbuddyRefreshAhead = 86400
	// 派生命名空间：与插件同值，便于两套实现互相校对
	relayDeviceNamespace = "aiapi-relay/device/v1"
	relayDeviceFile      = "relay-device.json"
	// 外部设备盐文件（可选）：存在则优先于 runtime/relay-device.json。
	// 详细决策记录已移入知识库与提交说明。
	workbuddyDeviceSaltFileEnv = "WORKBUDDY_DEVICE_SALT_FILE"
	// 设备 token 文件（可选）：存在则额外发 X-Device-Token。
	workbuddyDeviceTokenFileEnv = "WORKBUDDY_DEVICE_TOKEN_FILE"
	// 派生命名空间覆盖（可选）：仅当要与插件算出同一组设备号时才需要。
	// 详细决策记录已移入知识库与提交说明。
	workbuddyDeviceNamespaceEnv = "WORKBUDDY_DEVICE_NAMESPACE"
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
	return (c.ExpiresAtMs/1000)-time.Now().Unix() < workbuddyRefreshAhead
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
	deviceSaltOnce  sync.Once
	deviceSaltVal   string
	deviceTokenOnce sync.Once
	deviceTokenVal  string
	// 命名空间同样只解析一次：relayDeviceDigest 在每次上游请求里被调用，
	// 反复读环境变量是无谓开销。
	deviceNamespaceOnce sync.Once
	deviceNamespaceVal  string
)

// relayDevicePath 盐文件路径
func (a *App) relayDevicePath() string {
	return filepath.Join(a.Cfg.RuntimeDir, relayDeviceFile)
}

// relayDeviceExternalPath 外挂盐文件路径（环境变量指定，可为空）
//
// 指向插件那份盐即可让网关与插件算出同一组设备号，见 workbuddyDeviceSaltFileEnv。
func relayDeviceExternalPath() string {
	return strings.TrimSpace(os.Getenv(workbuddyDeviceSaltFileEnv))
}

// ---- 合并自 workbuddy_part2.go ----

// 本文件由 workbuddy.go 按职责拆分而来（原文件超 200 行硬上限）。

// relayDeviceSalt 读取本机设备盐；不存在时生成一次并落盘
// 详细决策记录已移入知识库与提交说明。
func (a *App) relayDeviceSalt() string {
	deviceSaltOnce.Do(func() {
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

		if ext := relayDeviceExternalPath(); ext != "" {
			if salt := read(ext); salt != "" {
				deviceSaltVal = salt
				return
			}
		}

		path := a.relayDevicePath()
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
	return sha256Hex(relayDeviceNamespaceValue() + "\x00" + salt + "\x00" + purpose + "\x00" + accountKey)
}

// relayDeviceNamespaceValue 实际使用的派生命名空间
//
// 默认是本项目的常量；环境变量可覆盖成插件的命名空间，以便两边算出同一组设备号
// （需同时指向同一份盐，见 workbuddyDeviceSaltFileEnv）。
// 用 sync.Once 缓存：本函数在每次上游请求的摘要计算里被调用。
func relayDeviceNamespaceValue() string {
	deviceNamespaceOnce.Do(func() {
		if v := strings.TrimSpace(os.Getenv(workbuddyDeviceNamespaceEnv)); v != "" {
			deviceNamespaceVal = v
			return
		}
		deviceNamespaceVal = relayDeviceNamespace
	})
	return deviceNamespaceVal
}

// relayDeviceWorkBuddy WorkBuddy 设备头：36 位小写十六进制
// 详细决策记录已移入知识库与提交说明。
func (a *App) relayDeviceWorkBuddy(accountKey string) (machine, session string) {
	if ov := a.relayDeviceOverride(accountKey); ov != nil {
		return ov[0], ov[1]
	}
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

// workbuddyAcceptLanguage 语言头：国际版 en-US、国区 zh-CN
//
// 与插件 dsh-connect-workbuddy 的 acceptLanguageOf() 同规则。缺这个头不会直接被拒，
// 但它与 UA、Origin 同属"这条请求从哪来"的自述，缺一项就多一项可被静态规则挑出的差异。
func workbuddyAcceptLanguage(domain string) string {
	if WorkBuddyRegion(domain) == "global" {
		return "en-US"
	}
	return "zh-CN"
}

// workbuddyAttributionHeaders 归属头：这台客户端"是谁"，一次说清
//
// Name / Type / Product 三者**同值**（插件 balanced 档与官方客户端的做法）。
// 版本号取同一个常量，不写字面量——两个独立字面量正是版本升级时开始互相矛盾的方式。
func workbuddyAttributionHeaders(ideVersion string) []HeaderKV {
	out := []HeaderKV{
		{"X-Product", workbuddyAttributionName},
		{"X-IDE-Type", workbuddyAttributionName},
		{"X-IDE-Name", workbuddyAttributionName},
		{"X-Private-Data", "true"},
	}
	if ideVersion != "" {
		out = append(out, HeaderKV{"X-IDE-Version", ideVersion})
	}
	return out
}

// ---- 合并自 workbuddy_part3.go ----

// 本文件由 workbuddy.go 按职责拆分而来（原文件超 200 行硬上限）。

// WorkBuddyHeaders 构造 WorkBuddy 上游请求头（探测等无会话上下文场景，不启用旧会话接续）
func (a *App) WorkBuddyHeaders(cred *WorkBuddyCred, upstreamKey string) []HeaderKV {
	return a.WorkBuddyHeadersWithSession(cred, upstreamKey, "", "")
}

// WorkBuddyHeadersWithSession 构造 WorkBuddy 上游请求头。
//
// convID/rootID 非空表示旧会话接续：X-Conversation-ID 与 X-Root-Request-ID 用稳定派生值，
// 让上游按旧会话继续；X-Conversation-Request-ID / X-Conversation-Message-ID 仍每请求新生成。
// 为空时保持原行为（每请求 uuidv7）。
func (a *App) WorkBuddyHeadersWithSession(cred *WorkBuddyCred, upstreamKey, convID, rootID string) []HeaderKV {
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
		{"Accept-Language", workbuddyAcceptLanguage(domain)},
		{"Content-Type", "application/json"},
		{"X-Requested-With", "XMLHttpRequest"},
		{"Origin", origin},
		{"Referer", origin + "/"},
		{"User-Agent", workbuddyClientUA},
		{"Authorization", "Bearer " + token},
	}
	headers = append(headers, workbuddyAttributionHeaders(workbuddyClientVersion)...)
	headers = append(headers,
		HeaderKV{"x-codebuddy-request", "1"},
		HeaderKV{"X-Agent-Intent", "craft"},
		HeaderKV{"X-Agent-Purpose", "conversation"},
	)

	// 设备身份：按 uid 派生本账号专属的机器/会话 ID；整组发或整组不发
	if machine, session := a.relayDeviceWorkBuddy(uid); machine != "" && session != "" {
		headers = append(headers,
			HeaderKV{"X-Machine-ID", machine},
			HeaderKV{"X-Session-ID", session})
	}
	// 真实设备 token（可选）：有则带上，与派生 id 并存
	if tok := relayDeviceToken(); tok != "" {
		headers = append(headers, HeaderKV{"X-Device-Token", tok})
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

	// 会话头：国区与国际版都发（插件实测：官方向两侧都发，只在国际版是硬门槛）。
	// 详细决策记录已移入知识库与提交说明。
	if convID != "" && rootID != "" {
		headers = append(headers,
			HeaderKV{"X-Conversation-ID", convID},
			HeaderKV{"X-Conversation-Request-ID", uuidv7()},
			HeaderKV{"X-Conversation-Message-ID", uuidv7()},
			HeaderKV{"X-Root-Request-ID", rootID},
		)
	} else {
		rootID := uuidv7()
		for _, hk := range []string{
			"X-Conversation-ID", "X-Conversation-Request-ID",
			"X-Conversation-Message-ID", "X-Root-Request-ID",
		} {
			if hk == "X-Root-Request-ID" {
				headers = append(headers, HeaderKV{hk, rootID})
				continue
			}
			headers = append(headers, HeaderKV{hk, uuidv7()})
		}
	}
	return headers
}

// RelaySessionContinueEnabled 该渠道是否启用反代旧会话接续。
//
// 协议默认：WorkBuddy 支持旧会话接续（默认开），其余反代渠道默认关闭；
// 源级 relay_session_continue 三态覆盖优先（-1 跟随协议默认 / 0 关 / 1 开）。
func (a *App) RelaySessionContinueEnabled(src map[string]any) bool {
	if src != nil {
		if v, ok := src["relay_session_continue"]; ok && v != nil {
			switch intOf(src, "relay_session_continue") {
			case FeatureOn:
				return true
			case FeatureOff:
				return false
			}
		}
	}
	protocol := strings.ToLower(strings.TrimSpace(strOf(src, "protocol")))
	return protocol == "workbuddy"
}

// WorkBuddyContinueIDs 由客户端密钥与归一化会话 ID 派生稳定的会话/根请求 ID。
//
// 按 clientKeyID 域分离，避免不同密钥使用同一会话 ID 时互相串会话；
// 派生结果固定 32 位小写十六进制，与上游 uuid 形状一致。
func WorkBuddyContinueIDs(clientKeyID int, sessionID string) (convID, rootID string) {
	sessionID = strings.TrimSpace(sessionID)
	if sessionID == "" || clientKeyID <= 0 {
		return "", ""
	}
	conv := sha256Hex("aiapigo:wb-conv:" + Itoa(clientKeyID) + "|" + sessionID)[:32]
	root := sha256Hex("aiapigo:wb-root:" + Itoa(clientKeyID) + "|" + sessionID)[:32]
	return conv, root
}

// WorkBuddyDropThinkingKey 历史思考剥离开关（1=剥离，默认；0=保留回放）。
const WorkBuddyDropThinkingKey = "workbuddy_drop_thinking"

// WorkBuddyPrepareBody 修正请求体以适配 WorkBuddy 上游
// 详细决策记录已移入知识库与提交说明。
func (a *App) WorkBuddyPrepareBody(body map[string]any, domain string) map[string]any {
	out := copyMap(body)
	out["stream"] = true

	// tool_choice 与 messages 无关，先独立归一化
	workbuddyNormalizeToolChoice(out)

	// 思考档位换名：xhigh → max
	workbuddyNormalizeEffort(out)

	msgs, ok := out["messages"].([]any)
	if !ok {
		return out
	}
	// 规则表每请求取一次：内部按 settings 原文缓存编译结果，循环里不再重复解析
	gate := a.workbuddyGateTable()
	// 历史思考是否回放：默认剥离（0=保留），对齐官方插件的 dropAllThinking 开关
	dropThinking := a.SettingInt(WorkBuddyDropThinkingKey, 1) != 0
	for i, m := range msgs {
		mm, ok := m.(map[string]any)
		if !ok {
			continue
		}
		role, _ := mm["role"].(string)
		// 历史思考不回放给上游：与 66/304 的通用归一一致，避免模型被自己
		// 以前的思考越带越长、也避免每轮重复为这些内容付输入 token。
		if dropThinking {
			if _, has := mm["reasoning_content"]; has {
				a.qualityStrippedCount++
				delete(mm, "reasoning_content")
			}
		}
		if role == "developer" {
			mm["role"] = "system"
			role = "system"
		}
		// 只改上游会扫的两个 role：上游对 user / tool 的内容不做渠道校验，
		// 而那是调用方的原话，改了就是篡改用户输入。
		if role == "system" || role == "assistant" {
			mm["content"] = gate.stripContent(mm["content"])
		}
		msgs[i] = mm
	}

	// 首条必须是 system：国际版是硬门槛（400/11128），国区官方客户端也一直如此。
	// 插件 ensureSystemHead 对两侧都补，这里保持一致——只在 international 分支里补，
	// 正是历史上"缺陷只在国际版可见"的成因。
	firstRole := ""
	if len(msgs) > 0 {
		if fm, ok := msgs[0].(map[string]any); ok {
			firstRole, _ = fm["role"].(string)
		}
	}
	if strings.ToLower(strings.TrimSpace(firstRole)) != "system" {
		msgs = append([]any{map[string]any{
			"role":    "system",
			"content": "You are a helpful assistant.",
		}}, msgs...)
	}

	out["messages"] = msgs
	return out
}

// ---- 合并自 workbuddy_part4.go ----

// 本文件由 workbuddy.go 按职责拆分而来（原文件超 200 行硬上限）。

// workbuddyNormalizeToolChoice 把 OpenAI 各种 tool_choice 写法收敛成上游认识的形态
// 详细决策记录已移入知识库与提交说明。
func workbuddyNormalizeToolChoice(obj map[string]any) {
	raw, exists := obj["tool_choice"]
	if !exists {
		return
	}
	suppress := func() {
		delete(obj, "tools")
		delete(obj, "functions")
	}

	if s, ok := raw.(string); ok {
		// 字符串形态直接透传；只有 "none" 需要特殊处理
		if strings.EqualFold(strings.TrimSpace(s), "none") {
			delete(obj, "tool_choice")
			suppress()
		}
		return
	}

	m, ok := raw.(map[string]any)
	if !ok {
		delete(obj, "tool_choice")
		return
	}
	typ, _ := m["type"].(string)
	switch strings.ToLower(strings.TrimSpace(typ)) {
	case "none":
		delete(obj, "tool_choice")
		suppress()
	case "auto", "required":
		obj["tool_choice"] = strings.ToLower(strings.TrimSpace(typ))
	case "function":
		name := ""
		if fn, ok := m["function"].(map[string]any); ok {
			name, _ = fn["name"].(string)
		}
		if name == "" {
			name, _ = m["name"].(string)
		}
		if name = strings.TrimSpace(name); name != "" {
			obj["tool_choice"] = name
		} else {
			obj["tool_choice"] = "auto"
		}
	default:
		delete(obj, "tool_choice")
	}
}

// relayDeviceToken 读取真实设备 token（可选）
// 详细决策记录已移入知识库与提交说明。
func relayDeviceToken() string {
	deviceTokenOnce.Do(func() {
		path := strings.TrimSpace(os.Getenv(workbuddyDeviceTokenFileEnv))
		if path == "" {
			return
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			return
		}
		tok := strings.TrimSpace(string(raw))
		// token 会被拼进 HTTP 头：含空白/换行一律不认（防头注入）
		if tok == "" || strings.ContainsAny(tok, " \t\r\n") {
			return
		}
		deviceTokenVal = tok
	})
	return deviceTokenVal
}

// uuidv7 生成 32 位小写十六进制 UUIDv7（无连字符，与官方客户端请求 id 同形）
//
// 时间戳前缀取当前毫秒，正是 v7 的用途；后 10 字节随机。
func uuidv7() string {
	b := make([]byte, 16)
	ms := uint64(time.Now().UnixMilli())
	for i := 0; i < 6; i++ {
		b[i] = byte(ms >> (8 * (5 - i)))
	}
	if _, err := rand.Read(b[6:]); err != nil {
		// 随机源不可用时退回全零后再补版本/变体位，仍是合法形状
		for i := 6; i < 16; i++ {
			b[i] = 0
		}
	}
	b[6] = (b[6] & 0x0f) | 0x70 // version 7
	b[8] = (b[8] & 0x3f) | 0x80 // RFC4122 variant
	return hex.EncodeToString(b)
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
