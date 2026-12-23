package app

import (
	"strings"
	"testing"
)

// TestGeminiFeedBufferLimit_NoNewline 上游持续吐不含换行的字节流时，缓冲必须有 4MB 上限并入错。
func TestGeminiFeedBufferLimit_NoNewline(t *testing.T) {
	conv := NewGeminiStreamConverter("gemini")
	conv.Feed(strings.Repeat("x", streamMaxBufBytes+1))
	if conv.SSEError() == "" {
		t.Fatalf("超限后应报错，实际无错误")
	}
	if len(conv.buf) != 0 || len(conv.dataLines) != 0 || conv.pend != 0 {
		t.Fatalf("超限后应清空缓冲，实际 buf=%d dataLines=%d pend=%d", len(conv.buf), len(conv.dataLines), conv.pend)
	}
}

// TestGeminiFeedBufferLimit_DataLines 上游持续吐 data: 行但从不发空行（事件边界）时，
// dataLines 会无界累积，必须在 4MB 处终止。
func TestGeminiFeedBufferLimit_DataLines(t *testing.T) {
	conv := NewGeminiStreamConverter("gemini")
	// 每个 chunk 约 1MB 的 data: 行，全以换行结尾、无空行 → 事件永不闭合
	line := "data:" + strings.Repeat("y", 1020) + "\n"
	chunk := strings.Repeat(line, 1000) // ~1MB
	trig := false
	for i := 0; i < 8; i++ {
		conv.Feed(chunk)
		if conv.SSEError() != "" {
			trig = true
			break
		}
	}
	if !trig {
		t.Fatalf("dataLines 累积超过 4MB 后应触发缓冲超限")
	}
	if len(conv.dataLines) != 0 || conv.pend != 0 {
		t.Fatalf("超限后应清空 dataLines，实际 %d / pend=%d", len(conv.dataLines), conv.pend)
	}
}

// TestGeminiFeedBufferLimit_NormalStillWorks 正常带空行的事件边界仍应产出帧（上限不误伤正常流）。
func TestGeminiFeedBufferLimit_NormalStillWorks(t *testing.T) {
	conv := NewGeminiStreamConverter("gemini")
	out := conv.Feed("data:{\"candidates\":[]}\n\n")
	if conv.SSEError() != "" {
		t.Fatalf("正常流不应报错：%s", conv.SSEError())
	}
	_ = out // 具体帧内容由 GeminiStreamFrame 决定，这里只验证不触发缓冲上限
}
