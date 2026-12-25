// 阶段 5 统一思考渲染：五种协议 golden 输出与 Anthropic 出入向保留测试。
package app

import (
	"fmt"
	"strings"
	"testing"
)

func mustRender(t *testing.T, raw map[string]any, caps ModelCaps) (map[string]any, Downgrade) {
	t.Helper()
	spec := ParseThinkingSpec(raw, ThinkingPolicy{}, caps)
	fields, dg, err := RenderThinking(spec, caps)
	if err != nil {
		t.Fatalf("RenderThinking 意外返回错误：%v（spec=%+v）", err, spec)
	}
	return fields, dg
}

// TestRenderFiveProtocols 五种协议 golden 输出
func TestRenderFiveProtocols(t *testing.T) {
	raw := map[string]any{"reasoning_effort": "high"}

	// 1) OpenAI Chat reasoning_effort
	f, _ := mustRender(t, raw, knownCaps(ProtocolOpenAIReasoningEffort, "low", "high"))
	if f["reasoning_effort"] != "high" {
		t.Fatalf("openai_reasoning_effort 应为 high：%v", f)
	}

	// 2) OpenAI Responses reasoning 对象
	f, _ = mustRender(t, raw, knownCaps(ProtocolOpenAIResponses, "low", "high"))
	r, ok := f["reasoning"].(map[string]any)
	if !ok || r["effort"] != "high" || r["summary"] != "any" {
		t.Fatalf("openai_responses 应为 {effort:high,summary:any}：%v", f)
	}

	// 3) Anthropic thinking.budget_tokens
	caps := knownCaps(ProtocolAnthropicThinkingBudget, "low", "high")
	f, _ = mustRender(t, raw, caps)
	th, ok := f["thinking"].(map[string]any)
	if !ok || th["type"] != "enabled" || intOf(th, "budget_tokens") <= 0 {
		t.Fatalf("anthropic 应输出 thinking.enabled + budget_tokens：%v", f)
	}
	// 显式预算优先
	rawBudget := map[string]any{"thinking": map[string]any{"type": "enabled", "budget_tokens": 3000}}
	f, _ = mustRender(t, rawBudget, caps)
	if intOf(f["thinking"].(map[string]any), "budget_tokens") != 3000 {
		t.Fatalf("显式预算应原样采用：%v", f)
	}

	// 4) Gemini thinkingConfig
	gcaps := ModelCaps{SupportsThinking: true, CanDisable: true, Protocol: ProtocolGeminiThinkingConfig, Known: true}
	f, _ = mustRender(t, raw, gcaps)
	cfg, ok := f["thinkingConfig"].(map[string]any)
	if !ok || cfg["thinkingLevel"] != "high" || intOf(cfg, "thinkingBudget") <= 0 {
		t.Fatalf("gemini 应输出 thinkingConfig：%v", f)
	}
	// Gemini 关闭：thinkingBudget=0
	f, _ = mustRender(t, map[string]any{"thinking": map[string]any{"type": "disabled"}}, gcaps)
	if intOf(f["thinkingConfig"].(map[string]any), "thinkingBudget") != 0 {
		t.Fatalf("gemini 关闭应 thinkingBudget=0：%v", f)
	}

	// 5) 私有/其他协议沿用 thinking_object
	tcaps := ModelCaps{SupportsThinking: true, CanDisable: true, Protocol: string(FormThinkingObject), Known: true}
	f, _ = mustRender(t, raw, tcaps)
	th, ok = f["thinking"].(map[string]any)
	if !ok || th["type"] != "enabled" || f["reasoning_effort"] != "high" {
		t.Fatalf("私有协议应输出 thinking.enabled + 档位：%v", f)
	}
	// 关闭
	f, _ = mustRender(t, map[string]any{"thinking": map[string]any{"type": "disabled"}}, tcaps)
	if f["thinking"].(map[string]any)["type"] != "disabled" {
		t.Fatalf("thinking_object 关闭应写 disabled：%v", f)
	}
}

// TestRenderAnthropicOffNoThinking Anthropic 关闭时省略 thinking 字段
func TestRenderAnthropicOffNoThinking(t *testing.T) {
	caps := knownCaps(ProtocolAnthropicThinkingBudget, "low", "high")
	f, _ := mustRender(t, map[string]any{"thinking": map[string]any{"type": "disabled"}}, caps)
	if _, ok := f["thinking"]; ok {
		t.Fatalf("Anthropic 关闭不应输出 thinking 字段：%v", f)
	}
}

// TestRenderAnthropicAdaptive Adaptive 仅在协议支持时写 adaptive
func TestRenderAnthropicAdaptive(t *testing.T) {
	caps := ModelCaps{SupportsThinking: true, CanDisable: true, Protocol: ProtocolAnthropicThinkingBudget, Known: true}
	f, _ := mustRender(t, map[string]any{"thinking": map[string]any{"type": "adaptive"}}, caps)
	th, ok := f["thinking"].(map[string]any)
	if !ok || th["type"] != "enabled" {
		t.Fatalf("Anthropic 不认 adaptive，应降级为 enabled：%v", f)
	}
	// Gemini 协议才吃 adaptive
	gcaps := ModelCaps{SupportsThinking: true, CanDisable: true, Protocol: ProtocolGeminiThinkingConfig, Known: true}
	f, _ = mustRender(t, map[string]any{"thinking": map[string]any{"type": "adaptive"}}, gcaps)
	if f["thinkingConfig"].(map[string]any)["thinkingBudget"] != -1 {
		t.Fatalf("Gemini adaptive 应 budget=-1：%v", f)
	}
}

// TestChatRequestToAnthropicCarriesThinking OpenAI chat 请求带 thinking → Anthropic 字段
func TestChatRequestToAnthropicCarriesThinking(t *testing.T) {
	// 显式开关 + 预算
	chat := map[string]any{
		"model":    "claude-x",
		"messages": []any{map[string]any{"role": "user", "content": "hi"}},
		"thinking": map[string]any{"type": "enabled", "budget_tokens": 5000},
	}
	out := ChatRequestToAnthropic(chat)
	th, ok := out["thinking"].(map[string]any)
	if !ok || th["type"] != "enabled" || intOf(th, "budget_tokens") != 5000 {
		t.Fatalf("应携带 thinking 快照：%v", out)
	}
	// 只给 reasoning_effort，也要有 thinking（给默认预算）
	chat = map[string]any{
		"model":            "claude-x",
		"messages":         []any{map[string]any{"role": "user", "content": "hi"}},
		"reasoning_effort": "low",
	}
	out = ChatRequestToAnthropic(chat)
	th, ok = out["thinking"].(map[string]any)
	if !ok || th["type"] != "enabled" || intOf(th, "budget_tokens") <= 0 {
		t.Fatalf("reasoning_effort 应转成 thinking + 默认预算：%v", out)
	}
	// 关闭时不输出 thinking 字段（并且不残留 reasoning_effort）
	chat = map[string]any{
		"model":            "claude-x",
		"messages":         []any{map[string]any{"role": "user", "content": "hi"}},
		"thinking":         map[string]any{"type": "disabled"},
		"reasoning_effort": "high",
	}
	out = ChatRequestToAnthropic(chat)
	if _, ok := out["thinking"]; ok {
		t.Fatalf("关闭不应输出 thinking：%v", out)
	}
	// 既有字段行为不被破坏
	if out["model"] != "claude-x" || intOf(out, "max_tokens") <= 0 {
		t.Fatalf("既有字段必须保留：%v", out)
	}
}

// TestAnthropicContentToChatExKeepsThinking 入向 thinking 块保留为独立返回值
func TestAnthropicContentToChatExKeepsThinking(t *testing.T) {
	content := []any{
		map[string]any{"type": "thinking", "thinking": "先想一下"},
		map[string]any{"type": "text", "text": "答案"},
		map[string]any{"type": "tool_use", "id": "t1", "name": "f", "input": map[string]any{"a": 1}},
	}
	text, thinking, calls, results := AnthropicContentToChatEx(content)
	if text != "答案" {
		t.Fatalf("正文不应被 thinking 污染：%q", text)
	}
	if thinking != "先想一下" {
		t.Fatalf("thinking 文本应被保留：%q", thinking)
	}
	if len(calls) != 1 || len(results) != 0 {
		t.Fatalf("tool_use 配对不得受影响：calls=%d results=%d", len(calls), len(results))
	}
	// 旧接口保持原行为（丢弃 thinking）
	oldText, oldCalls, _ := AnthropicContentToChat(content)
	if oldText != "答案" || len(oldCalls) != 1 {
		t.Fatalf("旧接口行为不应改变：%q %v", oldText, oldCalls)
	}
}

// TestChatRequestToAnthropicToolPairing 工具配对不因思考改造而改变
func TestChatRequestToAnthropicToolPairing(t *testing.T) {
	chat := map[string]any{
		"model": "claude-x",
		"messages": []any{
			map[string]any{"role": "user", "content": "hi"},
			map[string]any{"role": "assistant", "content": "call", "tool_calls": []any{
				map[string]any{"id": "c1", "type": "function", "function": map[string]any{"name": "f", "arguments": `{"a":1}`}},
			}},
		},
	}
	out := ChatRequestToAnthropic(chat)
	msgs, _ := out["messages"].([]any)
	if len(msgs) != 2 {
		t.Fatalf("消息数量应保持：%v", msgs)
	}
	// 确保没有 thinking 字段被凭空添加
	if _, ok := out["thinking"]; ok {
		t.Fatalf("未表达思考时不应添加 thinking 字段：%v", out)
	}
	// 工具调用转换不受思考改造影响
	if !strings.Contains(fmt.Sprint(out), "tool_use") {
		t.Fatalf("assistant tool_calls 应转成 tool_use 块：%v", out)
	}
}
