// Qoder tool_calls 下标钳制（从 qoder_stream_part2.go 拆出）。
// 上游 index 由对端控制：只接受 0..64，越界/非法按到达顺序分配，绝不无界扩容。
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

// qoderToolSlotIndex 计算 tool_call 分片应落槽位：合法 index 直接用，
// 缺失沿用到达顺序 i，越界/非法按下一个可用下标；返回 -1 表示已满应丢弃。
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
