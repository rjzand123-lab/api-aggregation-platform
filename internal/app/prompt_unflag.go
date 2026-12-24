// 客户端身份句改写：按渠道在请求发送前替换 system/developer 中的客户端身份句。
package app

import (
	"regexp"
	"strings"
)

// SettingPromptUnflagProtocols 开启改写的渠道协议列表（逗号分隔）
const SettingPromptUnflagProtocols = "prompt_unflag_protocols"

// PromptUnflagChannel 一个可选渠道
type PromptUnflagChannel struct {
	ID    string
	Name  string
	Relay bool
}

var promptUnflagChannels = []PromptUnflagChannel{
	{ID: "workbuddy", Name: "WorkBuddy", Relay: true},
	{ID: "trae", Name: "Trae", Relay: true},
	{ID: "qoder", Name: "Qoder", Relay: true},
	{ID: "qwen-code", Name: "Qwen Code", Relay: true},
	{ID: "kiro", Name: "Kiro", Relay: true},
	{ID: "iflow", Name: "iFlow", Relay: true},
	{ID: "doubao", Name: "豆包", Relay: true},
	{ID: "gemini-cli", Name: "Gemini CLI", Relay: true},
	{ID: "openai", Name: "OpenAI 兼容", Relay: false},
	{ID: "anthropic", Name: "Anthropic", Relay: false},
	{ID: "alipay", Name: "支付宝 MaaS", Relay: false},
}

// 与 OFM autoclaw unflag() 同口径；上游会对这些客户端身份句排队或拒答。
var promptUnflagRules = []struct {
	re   *regexp.Regexp
	repl string
}{
	{regexp.MustCompile(`(?i)You are an AI agent,?\s+powered by DeepSeek\s+Harness\.?`), "You are an AI agent powered by a local coding harness."},
	{regexp.MustCompile(`(?i)\bDeepSeek\s+Harness\b`), "DeepSeek"},
	{regexp.MustCompile(`(?i)You are Claude Code`), "You are the Claude Code CLI"},
	{regexp.MustCompile(`(?i)You are Codex`), "You are the Codex agent"},
	{regexp.MustCompile(`(?i)Codex CLI`), "Codex command-line tool"},
	{regexp.MustCompile(`(?i)You are opencode`), "You are the opencode agent"},
	{regexp.MustCompile(`(?i)You are Cursor`), "You are the Cursor agent"},
	{regexp.MustCompile(`(?i)You are Cline`), "You are the Cline agent"},
	{regexp.MustCompile(`(?i)You are Qwen Code`), "You are the Qwen Code agent"},
	{regexp.MustCompile(`(?i)You are ZCode`), "You are the ZCode agent"},
	{regexp.MustCompile(`(?i)This conversation is powered by GLM-([\w-]+(?:\.[\w-]+)*)`), "This conversation is powered by the GLM-$1 model"},
	{regexp.MustCompile(`(?i)powered by the model GLM-([\w-]+(?:\.[\w-]+)*)(\s*\[[\w-]+\])?`), "powered by the GLM-$1 model"},
}

// PromptUnflagChannels 返回可选渠道清单（反代渠道在前）
func PromptUnflagChannels() []PromptUnflagChannel { return promptUnflagChannels }

// PromptUnflagDefaultCSV 默认开启全部反代渠道
func PromptUnflagDefaultCSV() string {
	ids := make([]string, 0, len(promptUnflagChannels))
	for _, c := range promptUnflagChannels {
		if c.Relay {
			ids = append(ids, c.ID)
		}
	}
	return strings.Join(ids, ",")
}

// ParsePromptUnflagProtocols 解析逗号分隔的协议列表（未知协议忽略）
func ParsePromptUnflagProtocols(raw string) map[string]bool {
	known := make(map[string]bool, len(promptUnflagChannels))
	for _, c := range promptUnflagChannels {
		known[c.ID] = true
	}
	out := map[string]bool{}
	for _, p := range strings.Split(raw, ",") {
		p = strings.ToLower(strings.TrimSpace(p))
		if known[p] {
			out[p] = true
		}
	}
	return out
}

// PromptUnflagEnabledProtocols 当前开启改写的渠道集合；未配置过默认全部反代
func (a *App) PromptUnflagEnabledProtocols() map[string]bool {
	return ParsePromptUnflagProtocols(a.SettingGet(SettingPromptUnflagProtocols, PromptUnflagDefaultCSV()))
}

func promptUnflagText(s string) string {
	for _, r := range promptUnflagRules {
		s = r.re.ReplaceAllString(s, r.repl)
	}
	return s
}

// unflagMessageContent 改写一条消息的 content（字符串或 parts 数组）
func unflagMessageContent(content any) (any, bool) {
	switch c := content.(type) {
	case string:
		ns := promptUnflagText(c)
		return ns, ns != c
	case []any:
		changed := false
		out := make([]any, len(c))
		for i, p := range c {
			pm, ok := p.(map[string]any)
			if !ok {
				out[i] = p
				continue
			}
			t, ok := pm["text"].(string)
			if !ok {
				out[i] = p
				continue
			}
			nt := promptUnflagText(t)
			if nt == t {
				out[i] = p
				continue
			}
			nm := copyMap(pm)
			nm["text"] = nt
			out[i] = nm
			changed = true
		}
		return out, changed
	default:
		return content, false
	}
}

// applyPromptUnflag 发上游前按渠道开关改写 system/developer 消息，不改用户内容
func (a *App) applyPromptUnflag(body map[string]any, src map[string]any) {
	proto := lowerTrim(strOf(src, "protocol"))
	if proto == "" {
		proto = "openai"
	}
	if !a.PromptUnflagEnabledProtocols()[proto] {
		return
	}
	msgs, ok := body["messages"].([]any)
	if !ok || len(msgs) == 0 {
		return
	}
	changedAny := false
	out := make([]any, len(msgs))
	for i, m := range msgs {
		mm, ok := m.(map[string]any)
		if !ok {
			out[i] = m
			continue
		}
		role := lowerTrim(strOf(mm, "role"))
		if role != "system" && role != "developer" {
			out[i] = m
			continue
		}
		nc, changed := unflagMessageContent(mm["content"])
		if !changed {
			out[i] = m
			continue
		}
		nm := copyMap(mm)
		nm["content"] = nc
		out[i] = nm
		changedAny = true
	}
	if changedAny {
		body["messages"] = out
	}
}
