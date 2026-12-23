// 挂起文案与 SSE 帧的约束测试。
package app

import (
	"encoding/json"
	"strings"
	"testing"
)

// moderationPendingBanned 判定期文案里一个都不许出现的定性词
//
// 出现在判定期＝替攻击者确认命中，误判时还收不回来。
var moderationPendingBanned = []string{
	"破甲", "越狱", "被拦截", "违规", "拦截", "封禁", "封号",
}

// assertModerationPendingTextClean 文案不得含定性词，也不得为空
func assertModerationPendingTextClean(t *testing.T, label, text string) {
	t.Helper()
	if strings.TrimSpace(text) == "" {
		t.Fatalf("%s 不能为空", label)
	}
	for _, bad := range moderationPendingBanned {
		if strings.Contains(text, bad) {
			t.Fatalf("%s 出现定性词 %q：%q（判定期文案只能描述状态，不下结论）", label, bad, text)
		}
	}
}

// TestModerationPendingTextClean 默认文案与后台覆盖值都必须过定性词检查
func TestModerationPendingTextClean(t *testing.T) {
	assertModerationPendingTextClean(t, "默认文案", ModerationPendingText())

	old := ModerationPendingText()
	defer SetModerationPendingText("")

	SetModerationPendingText("自定义：正在排队判定")
	if got := ModerationPendingText(); got != "自定义：正在排队判定" {
		t.Fatalf("后台覆盖值没生效：%q", got)
	}
	assertModerationPendingTextClean(t, "覆盖文案", ModerationPendingText())

	SetModerationPendingText("   ")
	if got := ModerationPendingText(); got != old {
		t.Fatalf("传空白应恢复默认，得到 %q 期望 %q", got, old)
	}
}

// TestModerationPendingReasonTextClean 判定结论短句同样不得出现定性词
func TestModerationPendingReasonTextClean(t *testing.T) {
	assertModerationPendingTextClean(t, "有问题分支", ModerationPendingReasonText(true, "x"))
	assertModerationPendingTextClean(t, "放行分支", ModerationPendingReasonText(false, "正常请求"))
	if ModerationPendingReasonText(false, "") != "" {
		t.Fatal("放行且无补充说明时应返回空串")
	}
	if !strings.Contains(ModerationPendingReasonText(false, "模型超时"), "模型超时") {
		t.Fatal("补充说明应被带进返回值")
	}
}

// TestModerationPendingSSEShape chat 帧必须是 data: 前缀 + 空行结尾
func TestModerationPendingSSEShape(t *testing.T) {
	frame := string(ModerationPendingSSE("gpt-test", "正在判定"))
	if !strings.HasPrefix(frame, "data: ") {
		t.Fatalf("帧必须以 \"data: \" 开头：%q", frame)
	}
	if !strings.HasSuffix(frame, "\n\n") {
		t.Fatalf("帧必须以空行结尾：%q", frame)
	}
	if strings.Contains(frame, "[DONE]") {
		t.Fatal("挂起帧不是结束帧，不得带 [DONE]")
	}

	payload := strings.TrimSuffix(strings.TrimPrefix(frame, "data: "), "\n\n")
	var obj map[string]any
	if err := json.Unmarshal([]byte(payload), &obj); err != nil {
		t.Fatalf("chat 帧 JSON 解析失败：%v，原文 %q", err, payload)
	}
	if obj["object"] != "chat.completion.chunk" {
		t.Fatalf("object 字段不对：%v", obj["object"])
	}
	if obj["model"] != "gpt-test" {
		t.Fatalf("model 字段没透传：%v", obj["model"])
	}
	choices, ok := obj["choices"].([]any)
	if !ok || len(choices) != 1 {
		t.Fatalf("choices 结构不对：%v", obj["choices"])
	}
	c0, _ := choices[0].(map[string]any)
	delta, _ := c0["delta"].(map[string]any)
	if delta["reasoning_content"] != "正在判定" {
		t.Fatalf("思考内容没落在 reasoning_content：%v", delta)
	}
	if _, has := delta["content"]; has {
		t.Fatal("挂起文案不得写进 content，否则前端当成正式回答")
	}
}

// TestModerationPendingAnthropicSSEShape Anthropic 帧是 event 行 + data 行 + 空行
func TestModerationPendingAnthropicSSEShape(t *testing.T) {
	raw := string(ModerationPendingAnthropicSSE("正在判定"))
	if !strings.HasSuffix(raw, "\n\n") {
		t.Fatalf("Anthropic 帧必须以空行结尾：%q", raw)
	}

	frames := strings.Split(strings.TrimSuffix(raw, "\n\n"), "\n\n")
	if len(frames) != 2 {
		t.Fatalf("应产出 start+delta 两个帧，实际 %d：%q", len(frames), raw)
	}

	seenEvent, seenType := "", ""
	var thinkingText string
	for _, f := range frames {
		lines := strings.Split(f, "\n")
		if len(lines) != 2 || !strings.HasPrefix(lines[0], "event: ") || !strings.HasPrefix(lines[1], "data: ") {
			t.Fatalf("Anthropic 帧必须是 event 行 + data 行：%q", f)
		}
		event := strings.TrimPrefix(lines[0], "event: ")
		var obj map[string]any
		if err := json.Unmarshal([]byte(strings.TrimPrefix(lines[1], "data: ")), &obj); err != nil {
			t.Fatalf("Anthropic 帧 JSON 解析失败：%v，原文 %q", err, lines[1])
		}
		if obj["type"] != event {
			t.Fatalf("event 名 %q 与 data.type %v 不一致", event, obj["type"])
		}
		if obj["index"] != float64(0) {
			t.Fatalf("index 必须为 0（首个块）：%v", obj["index"])
		}
		switch event {
		case "content_block_start":
			seenEvent = event
			block, _ := obj["content_block"].(map[string]any)
			seenType, _ = block["type"].(string)
		case "content_block_delta":
			d, _ := obj["delta"].(map[string]any)
			if d["type"] != "thinking_delta" {
				t.Fatalf("delta.type 必须是 thinking_delta：%v", d["type"])
			}
			thinkingText, _ = d["thinking"].(string)
		}
	}
	if seenEvent != "content_block_start" || seenType != "thinking" {
		t.Fatalf("首个帧必须是 thinking 块，实际 %q/%q", seenEvent, seenType)
	}
	if thinkingText != "正在判定" {
		t.Fatalf("thinking 文本不对：%q", thinkingText)
	}
}

// TestModerationPendingSSETextClean 推到流里的文案同样不得含定性词
func TestModerationPendingSSETextClean(t *testing.T) {
	text := ModerationPendingText()
	if !strings.Contains(string(ModerationPendingSSE("m", text)), "reasoning_content") {
		t.Fatal("chat 帧缺 reasoning_content 字段")
	}
	if !strings.Contains(string(ModerationPendingAnthropicSSE(text)), "thinking_delta") {
		t.Fatal("Anthropic 帧缺 thinking_delta 事件")
	}
	assertModerationPendingTextClean(t, "流内文案", text)
}
