package app

import (
	"strings"
	"testing"
)

// TestDoubaoFeedBufferLimit 上游持续不吐帧边界时，缓冲必须有 4MB 上限并入错，不得无界增长。
func TestDoubaoFeedBufferLimit(t *testing.T) {
	conv := NewDoubaoStreamConverter("doubao")
	conv.Feed(strings.Repeat("x", streamMaxBufBytes+1))
	if msg := conv.SSEError(); msg == "" {
		t.Fatalf("超限后应报错，实际无错误")
	}
	if len(conv.buf) != 0 {
		t.Fatalf("超限后应清空缓冲，实际残留 %d 字节", len(conv.buf))
	}
}

// TestDoubaoFeedBufferLimitIncremental 分片累积到超限也必须触发（真实上游是分片到达）。
func TestDoubaoFeedBufferLimitIncremental(t *testing.T) {
	conv := NewDoubaoStreamConverter("doubao")
	chunk := strings.Repeat("y", 1<<20) // 1MB，无帧边界
	for i := 0; i < 8; i++ {
		conv.Feed(chunk)
		if conv.SSEError() != "" {
			break
		}
	}
	if conv.SSEError() == "" {
		t.Fatalf("累积多兆无边界字节后应触发缓冲超限")
	}
}

// TestQoderFeedBufferLimit 同上（Qoder 私有管道）。
func TestQoderFeedBufferLimit(t *testing.T) {
	conv := NewQoderStreamConverter()
	conv.Feed(strings.Repeat("x", streamMaxBufBytes+1))
	if msg := conv.SSEError(); msg == "" {
		t.Fatalf("超限后应报错，实际无错误")
	}
	if len(conv.buf) != 0 {
		t.Fatalf("超限后应清空缓冲，实际残留 %d 字节", len(conv.buf))
	}
}
