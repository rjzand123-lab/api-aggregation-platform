// Qoder tool_calls 下标钳制：上游 index 由对端控制，越界/超大一律按到达
// 顺序分配下一个可用下标，绝不无界扩容（index=-1 会 panic，1e9 会 OOM）。
package app

import (
	"math"
	"strconv"
	"strings"
)

// maxQoderToolCallIdx 允许的最大 tool_calls 下标（含）
const maxQoderToolCallIdx = 64

// qoderToolSlotIndex 计算一个 tool_call 分片该落到哪个槽位（合法整数且在
// 0..maxQoderToolCallIdx 直接用；缺失或越界按到达顺序用下一个可用下标）。
func qoderToolSlotIndex(tc map[string]any, i, used int) int {
	if v, ok := tc["index"]; ok {
		if n, good := qoderToolIndexInRange(v); good {
			return n
		}
	}
	if i >= 0 && i <= maxQoderToolCallIdx && i < used {
		return i
	}
	return used
}

// qoderToolIndexInRange 解析 index 是否在合法范围内
func qoderToolIndexInRange(v any) (int, bool) {
	switch x := v.(type) {
	case float64:
		if math.IsNaN(x) || math.IsInf(x, 0) || x != math.Trunc(x) {
			return 0, false
		}
		n := int(x)
		if n < 0 || n > maxQoderToolCallIdx {
			return 0, false
		}
		return n, true
	case int:
		if x < 0 || x > maxQoderToolCallIdx {
			return 0, false
		}
		return x, true
	case string:
		s := strings.TrimSpace(x)
		if s == "" {
			return 0, false
		}
		n, err := strconv.Atoi(s)
		if err != nil || n < 0 || n > maxQoderToolCallIdx {
			return 0, false
		}
		return n, true
	}
	return 0, false
}
