// 本文件由 trae.go 按职责拆分而来（原文件超 200 行硬上限）。
package app

import (
	"strconv"
	"strings"
	"time"
)

// TraeTrimMessages 上下文裁剪（超出上游窗口会打成 4026）
//
// 与 PHP common/trae-trim.php 语义一致：budget<=0 不裁剪；超预算时保留
// 首条 system 与最近的消息，从最旧的非 system 消息开始丢。
func TraeTrimMessages(messages []any, budgetChars int) []any {
	if budgetChars <= 0 || len(messages) == 0 {
		return messages
	}
	total := 0
	for _, m := range messages {
		total += messageChars(m)
	}
	if total <= budgetChars {
		return messages
	}
	// 保留首条 system（若有），其余从尾部往前保留直到预算
	var system []any
	rest := messages
	if len(messages) > 0 {
		if m, ok := messages[0].(map[string]any); ok {
			if role, _ := m["role"].(string); role == "system" {
				system = messages[:1]
				rest = messages[1:]
			}
		}
	}
	keptRev := make([]any, 0, len(rest))
	used := 0
	for _, m := range system {
		used += messageChars(m)
	}
	// 始终保留最新一条（即使它自己就超预算）——否则用户当前的问题会被裁掉，
	// 表现为「模型答非所问」，比 4026 更难排查。
	for i := len(rest) - 1; i >= 0; i-- {
		c := messageChars(rest[i])
		if i < len(rest)-1 && used+c > budgetChars {
			break
		}
		used += c
		keptRev = append(keptRev, rest[i])
	}
	out := make([]any, 0, len(system)+len(keptRev))
	out = append(out, system...)
	for i := len(keptRev) - 1; i >= 0; i-- {
		out = append(out, keptRev[i])
	}
	return out
}

// messageChars 单条消息的字符数估算
func messageChars(m any) int {
	mm, ok := m.(map[string]any)
	if !ok {
		return 0
	}
	n := 0
	if s, ok := mm["content"].(string); ok {
		n += len(s)
	} else if arr, ok := mm["content"].([]any); ok {
		for _, b := range arr {
			if bm, ok := b.(map[string]any); ok {
				if t, ok := bm["text"].(string); ok {
					n += len(t)
				}
			}
		}
	}
	if tcs, ok := mm["tool_calls"].([]any); ok {
		for _, tc := range tcs {
			if tcm, ok := tc.(map[string]any); ok {
				n += len(strOf(tcm, "id")) + 64
			}
		}
	}
	return n + 16
}

func toStringJP(vals []any) []string {
	out := make([]string, 0, len(vals))
	for _, v := range vals {
		if s, ok := v.(string); ok && s != "" {
			out = append(out, s)
		}
	}
	return out
}

// NowMs 当前毫秒时间戳（跨包使用）
func NowMs() int64 { return nowMs() }

func nowMs() int64 {
	return time.Now().UnixMilli()
}

var _ = strconv.Itoa

// randomHex 生成 n 个十六进制字符的随机串
func randomHex(n int) string {
	b := make([]byte, (n+1)/2)
	if _, err := randRead(b); err != nil {
		return strings.Repeat("0", n)
	}
	s := hexEncode(b)
	if len(s) > n {
		return s[:n]
	}
	return s
}
