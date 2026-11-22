// WorkBuddy 反代协议（protocol=workbuddy）。
//
// WorkBuddy 上游是 OpenAI 方言（/v2/chat/completions，标准 SSE），与普通 OpenAI 源的
// 唯一差别是鉴权不是单个 Bearer，而是一整套官方客户端身份头 —— 缺任何一个都可能被
// 上游按「非官方客户端」拒绝。
//
// 本项目是纯 Go 服务，common/ 下的 PHP 文件是不执行的历史死代码（原 PHP 站已删除），
// 修改行为**只改这里的 Go 代码**。出站形态的对齐基准是服务器上实际在跑的
// DSH 插件 dsh-connect-workbuddy（$DSH_HOME/profiles/web/node_modules/ 下），
// 那才是活的可参照实现。
//
// 以下每一条都是实测约束：
//   - 强制 stream=true：上游只走 SSE
//   - role=developer → system：上游拒绝 developer 角色（国区 400/11128）
//   - 抹掉 "DeepSeek Harness" 指纹：上游抽样拦截该字样
//   - 首条必须是 system：国际版是硬门槛（400/11128「first message is not
//     system prompt」），国区官方客户端也一直如此，故两侧都补
//   - X-Conversation-* 会话头：国际版缺则 400/11128；国区不校验但官方也发，
//     故两侧都发（只在一侧发正是历史缺陷只在国际版暴露的成因）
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
	//
	// 为什么允许外挂：插件 dsh-connect-workbuddy 用的是自己的
	// $DSH_HOME/.workbuddy-device.json，两套盐不同 → 同一账号在本网关与插件里
	// 表现为两台不同机器，上游能看出矛盾。把它指到插件那份盐即可让两边算出
	// 完全相同的 X-Machine-ID / X-Session-ID。
	//
	// 默认空 = 用本项目自己的盐（行为与升级前一致）；不做自动探测，
	// 因为跨用户读别人的家目录既读不到也不该读。
	workbuddyDeviceSaltFileEnv = "WORKBUDDY_DEVICE_SALT_FILE"
	// 设备 token 文件（可选）：存在则额外发 X-Device-Token。
	workbuddyDeviceTokenFileEnv = "WORKBUDDY_DEVICE_TOKEN_FILE"
	// 派生命名空间覆盖（可选）：仅当要与插件算出同一组设备号时才需要。
	//
	// 单改盐不够——命名空间也是摘要输入的一部分。要用插件那份身份，两个都得对齐：
	//   WORKBUDDY_DEVICE_SALT_FILE=$DSH_HOME/.workbuddy-device.json
	//   WORKBUDDY_DEVICE_NAMESPACE=dsh-connect-workbuddy/device/v1
	// 默认空 = 保留本项目的命名空间（升级前后设备号不变）。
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

// relayDeviceSalt 读取本机设备盐；不存在时生成一次并落盘
//
// 读不到/写不了时返回空串 —— 调用方据此整组不发设备头，
// 绝不现场造临时盐（每次请求都换设备号比不发更容易被判定异常）。
//
// 优先级：环境变量指定的外挂盐 > runtime/relay-device.json（不存在则生成）。
// 外挂盐只读不写：那是别家的文件，写它等于越权改别人的凭据来源。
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
//
// 两种来源（后者优先）：
//  1. 默认：本机盐 + 账号 uid 派生 → 同一账号稳定，不同账号不同（自动隔离）
//  2. 覆盖：relay_account_state 里为该账号存了 device_machine/device_session
//     （后台「更换设备」按钮写入）→ 直接用存的值
//
// 之所以要覆盖档：上游把设备号当风控维度，用户被标记时需要换一组干净的设备号，
// 而本机盐是全局的、改了会影响所有账号。按账号覆盖才是对的粒度。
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
	// 国区缺了不会被拒，但"只在一侧发"正是历史缺陷只在国际版暴露的原因。
	//
	// id 格式对齐官方客户端：32 位小写十六进制 UUIDv7。
	// 上游会把 X-Conversation-Message-ID 回显成 SSE 的 id、用量页也显示它，
	// 带连字符的 v4 会让同一账号在用量页上读起来像两个不同客户端。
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
	return headers
}

// WorkBuddyPrepareBody 修正请求体以适配 WorkBuddy 上游
//
// 五处改写（与 DSH 插件 prepareChatBody 对齐）：
//  1. 强制 stream=true —— 上游只走 SSE
//  2. role=developer → system
//  3. 抹掉系统提示里的 DeepSeek Harness 指纹（整句 + 兜底词组两步）
//  4. tool_choice 归一化：对象形态 → 上游认识的字符串形态
//  5. 补首条 system（国区与国际版都补，与插件 ensureSystemHead 一致）
func (a *App) WorkBuddyPrepareBody(body map[string]any, domain string) map[string]any {
	out := copyMap(body)
	out["stream"] = true

	// tool_choice 与 messages 无关，先独立归一化
	workbuddyNormalizeToolChoice(out)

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
		mm["content"] = workbuddyStripContentFingerprint(mm["content"])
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

// workbuddyStripContentFingerprint 抹除 content 里的指纹
//
// 覆盖纯字符串与 array-of-parts 两种形状：校验只认文本、不认角色，
// 只改 system 的字符串形态会漏掉工具结果或用户轮里被引用的副本。
// 未知形状原样返回，不猜不篡改。
func workbuddyStripContentFingerprint(content any) any {
	switch c := content.(type) {
	case string:
		return workbuddyStripFingerprint(c)
	case []any:
		for i, part := range c {
			pm, ok := part.(map[string]any)
			if !ok {
				continue
			}
			if text, ok := pm["text"].(string); ok {
				pm["text"] = workbuddyStripFingerprint(text)
				c[i] = pm
			}
		}
		return c
	default:
		return content
	}
}

// workbuddyNormalizeToolChoice 把 OpenAI 各种 tool_choice 写法收敛成上游认识的形态
//
// 上游只认字符串（auto/required/具体函数名），对象形态会被当非法参数拒绝：
//   - {"type":"none"} 或 "none" → 删 tool_choice **并删 tools/functions**
//     （上游不认 "none"，只能靠不发工具来表达"本轮别调工具"）
//   - {"type":"auto"|"required"} → 退化成对应字符串
//   - {"type":"function","function":{"name":"x"}} → "x"
//   - 其余无法表达的 → 删掉（宁可不指定，也不发一个注定被拒的字段）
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

// 指纹正则：整句优先，再兜底抹掉残留的 vendor 词组
var (
	reDeepSeekHarness = regexp.MustCompile(`(?i)\bDeepSeek[\s_-]*Harness\b`)
	// 整句版：吃掉句尾标点，替换成完整一句，避免留下 "powered by the ." 残句
	reHarnessIdentitySentence = regexp.MustCompile(`(?i)You are an AI agent powered by (?:the )?DeepSeek[\s_-]*Harness[.,]?`)
)

// workbuddyStripFingerprint 移除 "DeepSeek Harness" 指纹
//
// 分两步：先替换整句保住语义，再兜底抹掉任何别的句式（引用/翻译/拼接）里
// 残留的 vendor 词组。上游认的是"你自报是 DeepSeek Harness 客户端"这个
// 二元组，所以只要该词组不出现在请求里就够了。
func workbuddyStripFingerprint(text string) string {
	if text == "" || !strings.Contains(strings.ToLower(text), "harness") {
		return text
	}
	text = reHarnessIdentitySentence.ReplaceAllString(text, "You are an AI coding agent.")
	return reDeepSeekHarness.ReplaceAllString(text, "the coding assistant")
}

// relayDeviceToken 读取真实设备 token（可选）
//
// 来源由环境变量指定；读不到/为空返回空串，调用方据此不发该头。
// 与插件 dsh-connect-workbuddy 的 deviceToken.file 同一语义（每进程首次读取后恒定）。
// relayDeviceToken 读取真实设备 token（可选）
//
// 来源由环境变量指定；读不到/为空返回空串，调用方据此不发该头。
// 与插件 dsh-connect-workbuddy 的 deviceToken.file 同一语义（每进程首次读取后恒定）。
//
// 用 sync.Once 缓存：这个函数在**每一次上游请求**的头构造里被调用，
// 每次读盘等于给每个请求加一次同步 IO。token 本身是长生命周期凭据，
// 进程内读一次就够；要换 token 就重启服务（与盐的语义一致）。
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
