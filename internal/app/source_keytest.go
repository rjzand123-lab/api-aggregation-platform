// 单行可用性测试的辅助函数（截断 / 错误体压行）。
//
// 历史说明（2026-11-26）：本文件原本还包含 TestSourceKey 的**独立实现**
// （自己 BuildRequest + ForwardOnce，绕过 sendAndRepair）。那套实现与线上
// 真实转发在五处行为不一致，是管理端「测试按钮千奇百怪」的根因，
// 已整体迁到 source_test_pipeline.go（走 attempt 同一出口）。
// 这里只保留两个纯文本处理函数，供测试管线与路由层共用。
//
// 关联：source_test_pipeline.go（调用方）。
package app

import "strings"

// sourceTestClip 按 rune 截断，避免切坏多字节字符
func sourceTestClip(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "…"
}

// sourceTestSnippet 错误体压成一行短串
//
// 上游错误体可能是 JSON 也可能是纯文本，这里统一压成一行，
// 避免把整段 HTML/大 JSON 塞进前端提示。
func sourceTestSnippet(b []byte) string {
	s := strings.Join(strings.Fields(strings.TrimSpace(string(b))), " ")
	if s == "" {
		return ""
	}
	return sourceTestClip(s, 200)
}
