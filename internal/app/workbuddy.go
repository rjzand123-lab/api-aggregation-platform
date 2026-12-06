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
//   - 改写「渠道校验」指纹：上游按子串扫 system/assistant 的提示词，命中
//     「第三方 agent 系统提示」等一组句子即 400/11-128（见 workbuddy_gatephrase.go）
//   - 首条必须是 system：国际版是硬门槛（400/11128「first message is not
//     system prompt」），国区官方客户端也一直如此，故两侧都补
//   - X-Conversation-* 会话头：国际版缺则 400/11128；国区不校验但官方也发，
//     故两侧都发（只在一侧发正是历史缺陷只在国际版暴露的成因）
//   - 设备标识按 uid 派生（一台设备一个账号），绝不发半对
package app

import (
	"encoding/json"
	"os"
	"path/filepath"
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
