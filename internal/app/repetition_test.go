// 复读检测契约测试
//
// 阈值来自 PHP：窗口 400 字符、单元 2~40 字符、连续 6 次触发。
// 测试要同时覆盖「该触发的触发」与「不该触发的别误伤」——
// 后者更重要：误伤会把正常的 Markdown 表格/代码块截断。
package app

import (
	"net/http/httptest"
	"strings"
	"testing"
)

func TestDetectRepetitionTriggers(t *testing.T) {
	cases := []struct {
		name string
		text string
	}{
		{"中文短句重复", strings.Repeat("你好", 8)},
		{"英文单词重复", strings.Repeat("hello ", 8)},
		{"三字短句重复", strings.Repeat("对对对", 8)},
		{"带前文的重复", "这是一段正常开头，" + strings.Repeat("对对对", 8)},
	}
	for _, c := range cases {
		if !DetectRepetition(c.text) {
			t.Errorf("%s：应判定为复读，实际未判定\ntext=%q", c.name, c.text)
		}
	}
}

func TestDetectRepetitionMinimumLength(t *testing.T) {
	// 边界：最小可检测长度 = RepetitionUnitMin * RepetitionTrigger = 12 字符。
	// 短于 12 的窗口一律不判定（连 2 字单元重复 6 次都放不下）。
	//
	// 注意 20 个单字**会**触发：L=2 时单元是「啊啊」，20 字符正好重复 10 次。
	// 这是算法自然结果（PHP 同样如此），不是 bug——12 字符以上才检测，
	// 短语气词（"啊啊啊"）仍在阈值之下不受影响。
	if DetectRepetition(strings.Repeat("啊", 10)) {
		t.Fatalf("10 字符低于最小检测长度 12，不应触发")
	}
	if !DetectRepetition(strings.Repeat("啊", 20)) {
		t.Fatalf("20 字符重复应触发（L=2 时重复 10 次）")
	}
}

func TestDetectRepetitionNoFalsePositive(t *testing.T) {
	cases := []struct {
		name string
		text string
	}{
		{"正常句子", "今天天气不错，适合出门散步。你觉得呢？"},
		{"代码块", "```go\nfunc main() {\n\tfmt.Println(\"hi\")\n}\n```"},
		{"Markdown 表格", "| 名称 | 值 |\n|---|---|\n| a | 1 |\n| b | 2 |"},
		{"重复不足阈值", strings.Repeat("你好", 4)},
		{"分隔线", "---\n---\n---\n---"},
		{"空串", ""},
		{"短文本", "hi"},
		{"列举不同项", "苹果、香蕉、橙子、葡萄、西瓜、桃子、梨子"},
	}
	for _, c := range cases {
		if DetectRepetition(c.text) {
			t.Errorf("%s：不应判定为复读，实际误判\ntext=%q", c.name, c.text)
		}
	}
}

func TestRepetitionDetectorAccumulates(t *testing.T) {
	// 单次增量很短，但累积到阈值后必须触发
	d := NewRepetitionDetector()
	triggered := false
	for i := 0; i < 12; i++ {
		if d.Feed("你好") {
			triggered = true
			break
		}
	}
	if !triggered {
		t.Fatalf("累积重复应触发熔断")
	}
	if !d.Stopped() {
		t.Fatalf("触发后 Stopped() 应为 true")
	}
}

func TestRepetitionDetectorStaysStopped(t *testing.T) {
	d := NewRepetitionDetector()
	for i := 0; i < 12; i++ {
		d.Feed("你好")
	}
	// 已停止后再喂任何内容都返回 true（调用方据此继续中断）
	if !d.Feed("完全不同的内容") {
		t.Fatalf("已停止的检测器应始终返回 true")
	}
}

func TestRepetitionDetectorWindowBounded(t *testing.T) {
	// 窗口必须有上限，否则长文本会无限增长吃内存
	d := NewRepetitionDetector()
	for i := 0; i < 2000; i++ {
		d.Feed("abcdefghij")
	}
	if len(d.buf) > RepetitionWindow {
		t.Fatalf("滚动窗口应被限制在 %d 字符内，实际 %d", RepetitionWindow, len(d.buf))
	}
}

func TestStreamTextDelta(t *testing.T) {
	chunk := chatChunk(map[string]any{
		"choices": []any{map[string]any{
			"index": 0, "delta": map[string]any{"content": "正文"},
		}},
	})
	if got := StreamTextDelta(chunk); got != "正文" {
		t.Fatalf("应提取正文，得到 %q", got)
	}

	// reasoning_content 不算正文（思考内容本就可能重复，算进去会误伤）
	reasonChunk := chatChunk(map[string]any{
		"choices": []any{map[string]any{
			"index": 0, "delta": map[string]any{"reasoning_content": "思考"},
		}},
	})
	if got := StreamTextDelta(reasonChunk); got != "" {
		t.Fatalf("reasoning_content 不应算作正文增量，得到 %q", got)
	}

	// [DONE] 与非 data 行都跳过
	if got := StreamTextDelta("data: [DONE]\n\nevent: ping\n"); got != "" {
		t.Fatalf("[DONE] 与 event 行不应产生增量，得到 %q", got)
	}
}

func TestRepDetectEnabled(t *testing.T) {
	if RepDetectEnabled(nil) {
		t.Fatalf("nil key 应视为关闭")
	}
	if RepDetectEnabled(map[string]any{"rep_detect": 0}) {
		t.Fatalf("rep_detect=0 应视为关闭")
	}
	if RepDetectEnabled(map[string]any{"rep_detect": 1}) != true {
		t.Fatalf("rep_detect=1 应视为开启")
	}
	if RepDetectEnabled(map[string]any{}) {
		t.Fatalf("未设置 rep_detect 应视为关闭")
	}
}

func TestPipeStreamRepTruncatesOnRepetition(t *testing.T) {
	// 端到端：开关打开时，复读流必须被截断且客户端收到正常收尾
	var frames []string
	for i := 0; i < 20; i++ {
		frames = append(frames, chatChunk(map[string]any{
			"choices": []any{map[string]any{
				"index": 0, "delta": map[string]any{"content": "你好"},
			}},
		}))
	}
	rec := httptest.NewRecorder()
	out := PipeStreamRep(rec, fakeFlusher{rec}, upstreamSSE(frames...), false, false, "", "m1", true)

	if out.FinishRsn != "repetition" {
		t.Fatalf("应标记为复读截断，得到 %q", out.FinishRsn)
	}
	body := rec.Body.String()
	// 必须给客户端正常收尾，不能裸断流
	if !strings.Contains(body, "finish_reason") {
		t.Fatalf("截断后应补末帧（含 finish_reason）：%s", body)
	}
	if !strings.Contains(body, "data: [DONE]") {
		t.Fatalf("截断后应补 [DONE]：%s", body)
	}
	// 截断后不应继续转发后续帧
	count := strings.Count(body, "你好")
	if count >= 20 {
		t.Fatalf("应截断输出，实际转发了 %d 个增量", count)
	}
}

func TestPipeStreamRepDisabledPassesThrough(t *testing.T) {
	// 开关关闭时：复读流必须原样透传（不误伤）
	var frames []string
	for i := 0; i < 20; i++ {
		frames = append(frames, chatChunk(map[string]any{
			"choices": []any{map[string]any{
				"index": 0, "delta": map[string]any{"content": "你好"},
			}},
		}))
	}
	rec := httptest.NewRecorder()
	out := PipeStreamRep(rec, fakeFlusher{rec}, upstreamSSE(frames...), false, false, "", "m1", false)

	if out.FinishRsn == "repetition" {
		t.Fatalf("开关关闭时不该触发复读截断")
	}
	if n := strings.Count(rec.Body.String(), "你好"); n != 20 {
		t.Fatalf("开关关闭时应原样透传 20 个增量，实际 %d", n)
	}
}
