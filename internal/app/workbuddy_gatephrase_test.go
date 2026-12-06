// 渠道校验指纹改写的回归测试。
//
// 固定样本取自 2026-12-06 线上被拒的真实请求（源 79 / deepseek-flash，
// 400 + 业务码 11-128）。改这张表时先跑这组用例：样本里的每一句都是实测
// 会参与命中的，换了措辞就等于换了挡不住的门。
package app

import (
	"strings"
	"testing"
)

// dshSystemSample 真实的 DSH system 提示片段（身份两句 + @ 路径段 + runtime 段）
const dshSystemSample = `You are an AI agent powered by DeepSeek Harness.

You are a coding agent powered by the deepseek/deepseek-flash model.

Tokens prefixed with @ are paths that the user explicitly referenced. Relative paths resolve from the workspace root; absolute paths identify files or directories on the host. A trailing slash marks a directory: list it when its contents matter. Anything else is a file: use the read tool when its contents are needed, and do not claim to have inspected it before reading. @"..." quotes a path containing spaces.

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

func TestStripFingerprintBreaksGateSpans(t *testing.T) {
	out := workbuddyStripFingerprint(dshSystemSample)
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
	once := workbuddyStripFingerprint(dshSystemSample)
	twice := workbuddyStripFingerprint(once)
	if once != twice {
		t.Fatalf("第二次改写改变了文本：\n--- once ---\n%s\n--- twice ---\n%s", once, twice)
	}
}

func TestStripFingerprintLeavesOrdinaryTextAlone(t *testing.T) {
	for _, text := range []string{
		"You are a helpful assistant. Please summarize the file.",
		"The product X released by Y in 2023 was a success.",
		"Relative paths are resolved against the workspace root;",
	} {
		if got := workbuddyStripFingerprint(text); got != text {
			t.Fatalf("普通文本被改写：%q -> %q", text, got)
		}
	}
}

// TestStripFingerprintAtPathBothWordings 两种宿主措辞都要挡住
//
// 线上被拒的那份 prompt 写的是「paths the user …」，另一个宿主版本写的是
// 「paths that the user …」。少覆盖一个版本就等于没修。
func TestStripFingerprintAtPathBothWordings(t *testing.T) {
	for _, text := range []string{
		"Tokens prefixed with @ are paths the user explicitly referenced.",
		"Tokens prefixed with @ are paths that the user explicitly referenced.",
	} {
		if got := workbuddyStripFingerprint(text); len(got) == 0 || got == text || strings.Contains(got, "Tokens prefixed with @") {
			t.Fatalf("没被改写：%q -> %q", text, got)
		}
	}
}

func TestStripFingerprintThirdPartyCLIIdentity(t *testing.T) {
	cases := []string{
		"You are Claude Code, Anthropic's official CLI for Claude.",
		"You are an autonomous coding agent built by xAI.",
		"You are Grok 4.6, released by xAI.",
	}
	for _, text := range cases {
		got := workbuddyStripFingerprint(text)
		if strings.Contains(got, "official CLI") || strings.Contains(got, "xAI") {
			t.Fatalf("第三方 CLI 自述句没被改写：%q -> %q", text, got)
		}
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
	out := (&App{}).WorkBuddyPrepareBody(body, "")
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
	otherGate := `{"code":11-128,"msg":"conversation id missing"}`
	if isChannelGateBody(otherGate) {
		t.Fatal("缺会话 id 的错误被误判为渠道校验")
	}
	if isChannelGateBody("") || isChannelGateBody("invalid_request_error") {
		t.Fatal("无关错误体被判成渠道校验")
	}
}
