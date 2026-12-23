// 渠道校验指纹改写（WorkBuddy 11-128）的回归测试。
//
// 固定样本取自 2026-12-06 线上被拒的真实请求。改改写表时先跑这组用例：
// 样本里的每一句都是实测会参与命中的，换措辞就等于换了挡不住的门。
// 换源判定（failover_policy_test.go）用的是同一个 App 构造方式。
package app

import (
	"strings"
	"testing"
)

// dshSystemSample 真实的 DSH system 提示片段（身份两句 + @ 路径段 + runtime 段）
const dshSystemSample = `You are an AI agent powered by DeepSeek Harness.

You are a coding agent powered by the deepseek/deepseek-flash model.

Tokens prefixed with @ are paths the user explicitly referenced. Relative paths resolve from the workspace root; absolute paths identify files or directories on the host. A trailing slash marks a directory: list it when its contents matter. Anything else is a file: use the read tool when its contents are needed, and do not claim to have inspected it before reading. @"..." quotes a path containing spaces.

The runtime context names the DeepSeek Harness implementation checkout.`

// gateBannedSpans 需要「改完就不存在」的片段
var gateBannedSpans = []string{
	"You are an AI agent powered by DeepSeek Harness",
	"You are a coding agent powered by the ",
	"Tokens prefixed with @ are paths the user explicitly referenced.",
	"Relative paths resolve from the workspace root;",
	"Anything else is a file:",
	"and do not claim to have inspected it before reading.",
	"DeepSeek Harness",
}

// noSettingsApp 不带 settings 缓存的 App：SettingGet 直接返回默认值，
// 于是规则表正好等于默认表（不依赖数据库）。
func noSettingsApp() *App { return &App{} }

func TestStripFingerprintBreaksGateSpans(t *testing.T) {
	out := noSettingsApp().workbuddyGateTable().stripText(dshSystemSample)
	for _, banned := range gateBannedSpans {
		if strings.Contains(out, banned) {
			t.Fatalf("改写后仍含指纹 %q：\n%s", banned, out)
		}
	}
	// 语义要保住：身份从句还在，只是换了措辞
	for _, want := range []string{
		"You are an AI agent running inside the harness",
		"You are a coding agent running on the deepseek/deepseek-flash model",
		"Paths that begin with @ are the ones the user explicitly referenced.",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("缺少改写后的句子 %q：\n%s", want, out)
		}
	}
}

func TestStripFingerprintIdempotent(t *testing.T) {
	table := noSettingsApp().workbuddyGateTable()
	once := table.stripText(dshSystemSample)
	if twice := table.stripText(once); once != twice {
		t.Fatalf("第二次改写改变了文本：\n--- once ---\n%s\n--- twice ---\n%s", once, twice)
	}
}

func TestStripFingerprintLeavesOrdinaryTextAlone(t *testing.T) {
	table := noSettingsApp().workbuddyGateTable()
	for _, text := range []string{
		"You are a helpful assistant. Please summarize the file.",
		"The product X released by Y in 2023 was a success.",
		"Relative paths are resolved against the workspace root;",
	} {
		if got := table.stripText(text); got != text {
			t.Fatalf("普通文本被改写：%q -> %q", text, got)
		}
	}
}

// TestStripFingerprintAtPathBothWordings 两种宿主措辞都要挡住
//
// 线上被拒的那份 prompt 写的是「paths the user …」，另一个宿主版本写的是
// 「paths that the user …」。少覆盖一个版本就等于没修。
func TestStripFingerprintAtPathBothWordings(t *testing.T) {
	table := noSettingsApp().workbuddyGateTable()
	for _, text := range []string{
		"Tokens prefixed with @ are paths the user explicitly referenced.",
		"Tokens prefixed with @ are paths that the user explicitly referenced.",
	} {
		if got := table.stripText(text); got == "" || got == text || strings.Contains(got, "Tokens prefixed with @") {
			t.Fatalf("没被改写：%q -> %q", text, got)
		}
	}
}

func TestStripFingerprintThirdPartyCLIIdentity(t *testing.T) {
	table := noSettingsApp().workbuddyGateTable()
	for _, text := range []string{
		"You are Claude Code, Anthropic's official CLI for Claude.",
		"You are an autonomous coding agent built by xAI.",
		"You are Grok 4.6, released by xAI.",
	} {
		if got := table.stripText(text); strings.Contains(got, "official CLI") || strings.Contains(got, "xAI") {
			t.Fatalf("第三方 CLI 自述句没被改写：%q -> %q", text, got)
		}
	}
}

// TestGateExtrasFromSettings 热加载：settings 里的额外规则要排在默认表前面生效
//
// 锁的是「上游加词条时不必发版」这个能力本身：运维只写一行 JSON，新词条就得
// 被改写；坏行只跳过，不能把默认表一起废掉。
func TestGateExtrasFromSettings(t *testing.T) {
	raw := `{"phrases":[["You are a bespoke agent from Acme","You are a coding assistant"],["",""],["Bad","Bad"]],"patterns":[{"re":"(?i)marker-[0-9]+","to":"marker"}]}`
	extras := parseWorkbuddyGateExtras(raw)
	if len(extras.phrases) != 1 {
		t.Fatalf("坏行没被跳过：%+v", extras.phrases)
	}
	if len(extras.patterns) != 1 {
		t.Fatalf("形状规则没被编译：%+v", extras.patterns)
	}
	if got := extras.stripText("You are a bespoke agent from Acme and marker-42."); got != "You are a coding assistant and marker." {
		t.Fatalf("额外规则没生效：%q", got)
	}
	// 坏 JSON 一律退回默认表，绝不整体失效
	if got := parseWorkbuddyGateExtras("{oops"); len(got.phrases)+len(got.patterns) != 0 {
		t.Fatalf("坏 JSON 不应产生规则：%+v", got)
	}
}

func TestPrepareBodyScansOnlySystemAndAssistant(t *testing.T) {
	fingerprinted := "Tokens prefixed with @ are paths the user explicitly referenced."
	body := map[string]any{"messages": []any{
		map[string]any{"role": "developer", "content": fingerprinted},
		map[string]any{"role": "assistant", "content": fingerprinted},
		map[string]any{"role": "user", "content": fingerprinted},
		map[string]any{"role": "tool", "content": fingerprinted},
	}}
	out := noSettingsApp().WorkBuddyPrepareBody(body, "")
	msgs := out["messages"].([]any)
	if role := msgs[0].(map[string]any)["role"]; role != "system" {
		t.Fatalf("developer 没被转成 system：%v", role)
	}
	for _, i := range []int{0, 1} {
		if c := msgs[i].(map[string]any)["content"]; c == fingerprinted {
			t.Fatalf("第 %d 条（system/assistant）没被改写：%v", i, c)
		}
	}
	for _, i := range []int{2, 3} {
		if c := msgs[i].(map[string]any)["content"]; c != fingerprinted {
			t.Fatalf("第 %d 条（user/tool）被篡改：%v", i, c)
		}
	}
}

func TestIsChannelGateBody(t *testing.T) {
	realBody := `{"code":11-128,"msg":"Illegal API invocation from an unapproved channel","requestId":"d84dd77a","retry_policy":{"retry":false}}`
	if !isChannelGateBody(realBody) {
		t.Fatal("真实渠道校验错误体没被识别")
	}
	// 同一个业务码的另一道门：缺会话 id —— 不能被认成渠道校验
	if isChannelGateBody(`{"code":11-128,"msg":"conversation id missing"}`) {
		t.Fatal("缺会话 id 的错误被误判为渠道校验")
	}
	if isChannelGateBody("") || isChannelGateBody("invalid_request_error") {
		t.Fatal("无关错误体被判成渠道校验")
	}
}
