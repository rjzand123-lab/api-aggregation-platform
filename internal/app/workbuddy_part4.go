// 本文件由 workbuddy.go 按职责拆分而来（原文件超 200 行硬上限）。
package app

import (
	"crypto/rand"
	"encoding/hex"
	"os"
	"regexp"
	"strings"
	"time"
)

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
