package app

import (
	"encoding/binary"
	"testing"
)

// buildKiroFrame 构造一个真实的 AWS Event Stream 帧
func buildKiroFrame(headers map[string]string, payload []byte) []byte {
	var hb []byte
	for name, val := range headers {
		hb = append(hb, byte(len(name)))
		hb = append(hb, []byte(name)...)
		hb = append(hb, 7) // type=string
		var vlen [2]byte
		binary.BigEndian.PutUint16(vlen[:], uint16(len(val)))
		hb = append(hb, vlen[:]...)
		hb = append(hb, []byte(val)...)
	}
	total := 12 + len(hb) + len(payload) + 4
	out := make([]byte, 12, total)
	binary.BigEndian.PutUint32(out[0:4], uint32(total))
	binary.BigEndian.PutUint32(out[4:8], uint32(len(hb)))
	// preludeCRC 留 0（解析器不校验）
	out = append(out, hb...)
	out = append(out, payload...)
	var crc [4]byte
	out = append(out, crc[:]...)
	return out
}

// TestKiroFrameParse 帧解析：单帧、多帧、半帧
func TestKiroFrameParse(t *testing.T) {
	f1 := buildKiroFrame(map[string]string{":event-type": "assistantResponseEvent"},
		[]byte(`{"content":"Hello"}`))
	f2 := buildKiroFrame(map[string]string{":event-type": "messageMetadataEvent"}, []byte(`{}`))
	buf := append(f1, f2...)

	ok, frame, reason := KiroParseFrame(buf, 0)
	if !ok || frame == nil {
		t.Fatalf("第一帧解析失败: reason=%s", reason)
	}
	ev := KiroFrameEvent(frame)
	if ev.Type != KiroEventText || ev.Content != "Hello" {
		t.Errorf("事件错误: type=%v content=%q", ev.Type, ev.Content)
	}
	t.Logf("✓ 帧1: %s = %q", frame.Headers[":event-type"], ev.Content)

	ok2, frame2, _ := KiroParseFrame(buf, frame.Next)
	if !ok2 || frame2 == nil {
		t.Fatal("第二帧解析失败")
	}
	ev2 := KiroFrameEvent(frame2)
	if ev2.Type != KiroEventMeta {
		t.Errorf("帧2 应为 meta，实际 %v", ev2.Type)
	}
	t.Logf("✓ 帧2: meta")

	// 半帧：截断后应返回"数据不足"
	ok3, f3, r3 := KiroParseFrame(buf[:len(f1)-5], 0)
	if ok3 || f3 != nil {
		t.Errorf("半帧应返回 nil，实际 ok=%v", ok3)
	}
	t.Logf("✓ 半帧正确返回 nil (reason=%q)", r3)
}

// TestKiroFrameCorrupt 长度字段异常必须报错（不能按错误长度无限等）
func TestKiroFrameCorrupt(t *testing.T) {
	buf := make([]byte, 32)
	binary.BigEndian.PutUint32(buf[0:4], 99999999) // 超上限
	ok, _, reason := KiroParseFrame(buf, 0)
	if ok || reason != "bad_length" {
		t.Errorf("应报 bad_length，实际 ok=%v reason=%q", ok, reason)
	}
	t.Logf("✓ 长度异常正确报错")

	// 全零 / 极端短输入不得 panic
	for _, c := range [][]byte{nil, {}, make([]byte, 3), make([]byte, 11)} {
		func() {
			defer func() {
				if r := recover(); r != nil {
					t.Errorf("panic: %v", r)
				}
			}()
			KiroParseFrame(c, 0)
		}()
	}
	t.Logf("✓ 畸形输入无 panic")
}

// TestKiroTextExtraction 文本提取
func TestKiroTextExtraction(t *testing.T) {
	cases := []struct{ in any; want string }{
		{"hello", "hello"},
		{[]any{map[string]any{"type": "text", "text": "a"}, map[string]any{"type": "text", "text": "b"}}, "a\nb"},
		{[]any{map[string]any{"type": "image"}}, ""},
		{nil, ""},
	}
	for _, c := range cases {
		if got := KiroText(c.in); got != c.want {
			t.Errorf("KiroText(%v) = %q, want %q", c.in, got, c.want)
		}
	}
	t.Logf("✓ %d 组文本提取正确", len(cases))
}

// TestKiroSplitMessages 消息映射：交替合并、system 合并、占位符
func TestKiroSplitMessages(t *testing.T) {
	msgs := []any{
		map[string]any{"role": "system", "content": "你是助手"},
		map[string]any{"role": "user", "content": "第一问"},
		map[string]any{"role": "assistant", "content": "第一答"},
		map[string]any{"role": "user", "content": "第二问"},
		map[string]any{"role": "user", "content": "补充"},
	}
	out := KiroSplitMessages(msgs, "deepseek-3.2")
	current := out["current"].(string)
	history := out["history"].([]any)

	// system 应合并进首条 user
	if !contains(current, "第二问") || !contains(current, "补充") {
		t.Errorf("current 应含后两条 user: %q", current)
	}
	// history 应有 2 条：最后一条 user 被弹出作为 current，
	// 剩余是「user（含合并的 system）/ assistant」。与 PHP 行为一致。
	if len(history) != 2 {
		t.Errorf("history 应为 2 条，实际 %d", len(history))
	}
	// 首条应是 user 且含 system 文本
	first := history[0].(map[string]any)["userInputMessage"].(map[string]any)
	if !contains(first["content"].(string), "你是助手") {
		t.Errorf("首条 history 应含 system 文本: %v", first["content"])
	}
	t.Logf("✓ current=%q, history=%d 条", truncate(current, 30), len(history))

	// 空文本应占位
	out2 := KiroSplitMessages([]any{map[string]any{"role": "user", "content": ""}}, "m")
	if out2["current"] != "(empty placeholder)" {
		t.Errorf("空文本应占位，实际 %q", out2["current"])
	}
	t.Logf("✓ 空文本占位正确")
}

// TestKiroToolsPlaceholder 无工具时应注入占位工具（上游不接受空数组）
func TestKiroToolsPlaceholder(t *testing.T) {
	tools := KiroTools(map[string]any{})
	if len(tools) != 1 {
		t.Fatalf("应注入 1 个占位工具，实际 %d", len(tools))
	}
	spec := tools[0].(map[string]any)["toolSpecification"].(map[string]any)
	if spec["name"] != "no_tool_available" {
		t.Errorf("占位工具名错误: %v", spec["name"])
	}
	t.Logf("✓ 无工具时注入 no_tool_available")

	// 有工具时正常转换
	tools2 := KiroTools(map[string]any{
		"tools": []any{map[string]any{
			"function": map[string]any{"name": "get_weather", "description": "查天气"},
		}},
	})
	if len(tools2) != 1 {
		t.Errorf("应保留 1 个工具，实际 %d", len(tools2))
	}
	t.Logf("✓ 正常工具转换正确")
}

// TestKiroStreamConverter 流式转换：正文 + 收尾
func TestKiroStreamConverter(t *testing.T) {
	conv := NewKiroStreamConverter("test-model")
	f1 := buildKiroFrame(map[string]string{":event-type": "assistantResponseEvent"},
		[]byte(`{"content":"你好"}`))
	f2 := buildKiroFrame(map[string]string{":event-type": "messageMetadataEvent"}, []byte(`{}`))

	out, err := conv.Feed(f1)
	if err != "" {
		t.Fatalf("解析失败: %s", err)
	}
	if !contains(out, "你好") {
		t.Errorf("输出应含正文: %q", out)
	}
	t.Logf("✓ 正文帧转换: %d 字节", len(out))

	out2, _ := conv.Feed(f2)
	if !contains(out2, "finish_reason") || !contains(out2, "[DONE]") {
		t.Errorf("收尾帧应含 finish_reason 与 [DONE]: %q", out2)
	}
	t.Logf("✓ 收尾帧正确")

	// 分块喂入（模拟网络分包）
	conv2 := NewKiroStreamConverter("m")
	full := buildKiroFrame(map[string]string{":event-type": "assistantResponseEvent"},
		[]byte(`{"content":"分块"}`))
	var all string
	for i := 0; i < len(full); i += 7 {
		end := i + 7
		if end > len(full) {
			end = len(full)
		}
		o, e := conv2.Feed(full[i:end])
		if e != "" {
			t.Fatalf("分块解析失败: %s", e)
		}
		all += o
	}
	if !contains(all, "分块") {
		t.Errorf("分块喂入应能拼出正文: %q", all)
	}
	t.Logf("✓ 分块喂入正确")
}

// TestKiroCompletionFromEvents 非流式聚合
func TestKiroCompletionFromEvents(t *testing.T) {
	var raw []byte
	raw = append(raw, buildKiroFrame(map[string]string{":event-type": "assistantResponseEvent"},
		[]byte(`{"content":"聚合"}`))...)
	raw = append(raw, buildKiroFrame(map[string]string{":event-type": "messageMetadataEvent"},
		[]byte(`{}`))...)

	out, err := KiroCompletionFromEvents(raw, "m1")
	if err != nil {
		t.Fatalf("聚合失败: %v", err)
	}
	s := string(out)
	if !contains(s, `"object":"chat.completion"`) {
		t.Errorf("应为 chat.completion: %s", truncate(s, 120))
	}
	if !contains(s, "聚合") {
		t.Errorf("应含正文: %s", s)
	}
	t.Logf("✓ 非流式聚合正确")
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "..."
}

func contains(s, sub string) bool {
	return len(s) >= len(sub) && indexOf(s, sub) >= 0
}

func indexOf(s, sub string) int {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return i
		}
	}
	return -1
}
