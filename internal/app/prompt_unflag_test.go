package app

import (
	"strings"
	"testing"
)

func TestPromptUnflagText(t *testing.T) {
	in := "You are an AI agent powered by DeepSeek Harness.\nDeepSeek Harness rules"
	out := promptUnflagText(in)
	if strings.Contains(out, "DeepSeek Harness") {
		t.Fatalf("身份句应被改写干净，实际 %q", out)
	}
	if !strings.Contains(out, "local coding harness") {
		t.Fatalf("DSH 身份句应改为本地 coding harness，实际 %q", out)
	}
	if got := promptUnflagText("You are Claude Code"); got != "You are the Claude Code CLI" {
		t.Fatalf("Claude Code 身份句应改写，实际 %q", got)
	}
}

func TestPromptUnflagDefaultProtocols(t *testing.T) {
	got := ParsePromptUnflagProtocols(PromptUnflagDefaultCSV())
	for _, id := range []string{"workbuddy", "trae", "qoder", "qwen-code", "kiro", "iflow", "doubao", "gemini-cli"} {
		if !got[id] {
			t.Fatalf("默认应勾选反代渠道 %s", id)
		}
	}
	for _, id := range []string{"openai", "anthropic", "alipay"} {
		if got[id] {
			t.Fatalf("普通协议 %s 默认不应勾选", id)
		}
	}
	if n := len(ParsePromptUnflagProtocols("")); n != 0 {
		t.Fatalf("空设置应表示全部关闭，实际 %d 个", n)
	}
	picked := ParsePromptUnflagProtocols("qoder, unknown, QWEN-CODE")
	if !picked["qoder"] || !picked["qwen-code"] || len(picked) != 2 {
		t.Fatalf("应忽略未知协议并归一化大小写，实际 %v", picked)
	}
}

func TestApplyPromptUnflagMessages(t *testing.T) {
	a := noSettingsApp()
	sentence := "You are an AI agent powered by DeepSeek Harness."
	body := map[string]any{"messages": []any{
		map[string]any{"role": "system", "content": sentence},
		map[string]any{"role": "developer", "content": []any{map[string]any{"type": "text", "text": sentence}}},
		map[string]any{"role": "user", "content": sentence},
	}}
	a.applyPromptUnflag(body, map[string]any{"protocol": "qoder"})
	msgs := body["messages"].([]any)
	sys := msgs[0].(map[string]any)["content"].(string)
	if strings.Contains(sys, "DeepSeek Harness") || !strings.Contains(sys, "local coding harness") {
		t.Fatalf("system 身份句应被改写，实际 %q", sys)
	}
	dev := msgs[1].(map[string]any)["content"].([]any)[0].(map[string]any)["text"].(string)
	if !strings.Contains(dev, "local coding harness") {
		t.Fatalf("developer parts 身份句应被改写，实际 %q", dev)
	}
	if got := msgs[2].(map[string]any)["content"].(string); got != sentence {
		t.Fatalf("用户消息不应被改写，实际 %q", got)
	}

	// 默认未勾选的普通协议保持原样
	body2 := map[string]any{"messages": []any{map[string]any{"role": "system", "content": sentence}}}
	a.applyPromptUnflag(body2, map[string]any{"protocol": "openai"})
	if got := body2["messages"].([]any)[0].(map[string]any)["content"].(string); got != sentence {
		t.Fatalf("未勾选渠道不应改写，实际 %q", got)
	}
}
