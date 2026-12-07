// 本文件由 trae.go 按职责拆分而来（原文件超 200 行硬上限）。
package app

import (
	"strconv"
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
	// 保护所有 system 消息（不论位置），与 contexttrim_calc.go 的 estTokensSystem
	// 口径统一。旧实现只认 messages[0]，导致 agent 请求里的非首条 system（session-reminder、
	// AGENTS.md 注入、工具约束等行为规则）一旦触发裁剪就全部丢失，模型立刻失去规则约束。
	system := make([]any, 0, 4)
	rest := make([]any, 0, len(messages))
	for _, m := range messages {
		if mm, ok := m.(map[string]any); ok {
			if role, _ := mm["role"].(string); role == "system" {
				system = append(system, m)
				continue
			}
		}
		rest = append(rest, m)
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
	return dropOrphanToolMessages(out)
}

// dropOrphanToolMessages 裁掉中间历史后，tool 消息可能失去对应的 assistant.tool_calls。
// 上游会 400（tool_call_id not found）或模型无法把工具结果对应到调用。这里扫描输出，
// 丢弃没有匹配 tool_calls 的孤儿 tool 消息。
func dropOrphanToolMessages(msgs []any) []any {
	if len(msgs) == 0 {
		return msgs
	}
	known := map[string]bool{}
	for _, m := range msgs {
		mm, ok := m.(map[string]any)
		if !ok {
			continue
		}
		if role, _ := mm["role"].(string); role != "assistant" {
			continue
		}
		if tcs, ok := mm["tool_calls"].([]any); ok {
			for _, tc := range tcs {
				if tcm, ok := tc.(map[string]any); ok {
					if id := strOf(tcm, "id"); id != "" {
						known[id] = true
					}
				}
			}
		}
	}
	out := msgs[:0]
	changed := false
	for _, m := range msgs {
		mm, ok := m.(map[string]any)
		if ok {
			if role, _ := mm["role"].(string); role == "tool" {
				if id := strOf(mm, "tool_call_id"); id != "" && !known[id] {
					changed = true
					continue
				}
			}
		}
		out = append(out, m)
	}
	if !changed {
		return msgs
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

// randomHex 生成 n 个十六进制字符的随机串。
//
// 熵源失败时 panic，不返回全 0 或任何可预测串。旧实现失败时返回 n 个 "0"：

// 上游返回的 chatcmpl / toolu / session id 会全部撞成同一个值，且看起来合法。
// 与 install_part2.go、httpsrv/session.go 同一口径：fail-closed，由请求层
// 的 panic 兜底转 500，而不是把可预测值当成功返回。
func randomHex(n int) string {
	b := make([]byte, (n+1)/2)
	if _, err := randRead(b); err != nil {
		panic("crypto/rand 不可用（生成随机串失败）：" + err.Error())
	}
	s := hexEncode(b)
	if len(s) > n {
		return s[:n]
	}
	return s
}
