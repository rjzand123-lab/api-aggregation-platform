// Qoder tool_calls 下标钳制（从 qoder_stream_part2.go 拆出，原文件接近 200 行目标线）。
//
// 背景（2026-12-07 全仓审查）：上游返回的 tool_calls[].index 由对端完全控制，
// 旧实现直接拿它做切片下标与扩容循环：
//
//	"index": -1        → calls[-1] 越界 panic（流已开则断连，否则 500）
//	"index": 1000000   → 循环 append 一百万个 map，单请求约 200MB+
//	"index": 1000000000 → 直接 OOM 打死整个网关进程
//
// 对照：Responses 转换器用 map[int]*toolCall 天然免疫；这是 Qoder 单独走偏。
// 这里只接受 0..64（65 个槽位），越界/非法一律改为「按到达顺序分配下一个
// 可用下标」，绝不无界扩容。
package app

import (
	"math"
	"strconv"
	"strings"
)

// maxQoderToolCallIdx 上游 tool_calls[].index 允许的最大下标（含）。
//
// Qoder/中转在正常业务里也可能吐异常分片，不是「只防坏人」。上限取 64：
// OpenAI 单次回复的工具调用远少于此，足够宽容又不给内存放大留口子。
const maxQoderToolCallIdx = 64

// qoderToolSlotIndex 计算一个 tool_call 分片该落到哪个槽位。
//
//   - index 是合法整数且在 0..maxQoderToolCallIdx：直接用（同一下标的多帧
//     会合并到同一槽，符合 OpenAI 分片语义）
//   - index 缺失：沿用本 chunk 内的到达顺序 i（保持原有行为）
//   - index 越界 / 非整数 / NaN / Inf：不采信，按到达顺序用下一个可用下标
//
// 返回 -1 表示槽位已达上限，本分片应丢弃（调用方 continue）。
func qoderToolSlotIndex(tc map[string]any, i, used int) int {
	if v, ok := tc["index"]; ok {
		if n, good := qoderToolIndexInRange(v); good {
			return n
		}
		// 越界或非法的 index：不采信，落到下一个可用下标。
		if used > maxQoderToolCallIdx {
			return -1
		}
		return used
	}
	// 没有 index：保持原行为用 chunk 内顺序 i，但同样受上限约束。
	if i > maxQoderToolCallIdx {
		if used > maxQoderToolCallIdx {
			return -1
		}
		return used
	}
	return i
}

// qoderToolIndexInRange 判断上游 index 是否为可用下标（0..maxQoderToolCallIdx）。
//
// 浮点 NaN/Inf 与超范围值一律判为非法——Go 里 float64→int 对这类值是未定义
// 结果，可能得到巨负/巨正数，绝不能直接当切片下标。
func qoderToolIndexInRange(v any) (int, bool) {
	var f float64
	switch x := v.(type) {
	case int:
		if x < 0 || x > maxQoderToolCallIdx {
			return 0, false
		}
		return x, true
	case int64:
		if x < 0 || x > int64(maxQoderToolCallIdx) {
			return 0, false
		}
		return int(x), true
	case float64:
		f = x
	case string:
		n, err := strconv.Atoi(strings.TrimSpace(x))
		if err != nil || n < 0 || n > maxQoderToolCallIdx {
			return 0, false
		}
		return n, true
	default:
		return 0, false
	}
	if math.IsNaN(f) || math.IsInf(f, 0) {
		return 0, false
	}
	if f < 0 || f > float64(maxQoderToolCallIdx) {
		return 0, false
	}
	return int(f), true
}
