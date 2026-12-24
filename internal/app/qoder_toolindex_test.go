package app

import (
	"math"
	"testing"
)

// qoderChunkWithToolIndex 构造一个只含单个 tool_call 分片的 Qoder chunk
func qoderChunkWithToolIndex(idx any, name string) map[string]any {
	return map[string]any{
		"choices": []any{map[string]any{
			"delta": map[string]any{
				"tool_calls": []any{map[string]any{
					"index": idx,
					"id":    "call_1",
					"function": map[string]any{
						"name":      name,
						"arguments": "{}",
					},
				}},
			},
		}},
	}
}

// TestQoderMergeChunk_ToolCallIndexBoundary 覆盖 -1 / 1e9 / 正常值：
// 越界不得 panic，也不得无界扩容；内容仍须合并到位。
func TestQoderMergeChunk_ToolCallIndexBoundary(t *testing.T) {
	cases := []struct {
		name string
		idx  any
	}{
		{"negative", -1},
		{"huge", 1000000000},
		{"normal", 0},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			acc := map[string]any{"tool_calls": []any{}}
			qoderMergeChunk(qoderChunkWithToolIndex(c.idx, "fn-"+c.name), acc) // 不得 panic
			calls, _ := acc["tool_calls"].([]any)
			if len(calls) == 0 {
				t.Fatalf("%s: 至少应落一个槽位", c.name)
			}
			if len(calls) > maxQoderToolCallIdx+1 {
				t.Fatalf("%s: 槽位数 %d 超出上限 %d", c.name, len(calls), maxQoderToolCallIdx+1)
			}
			slot, _ := calls[len(calls)-1].(map[string]any)
			fn, _ := slot["function"].(map[string]any)
			if strAny(fn["name"]) != "fn-"+c.name {
				t.Fatalf("%s: 内容未合并，name=%v", c.name, fn["name"])
			}
		})
	}
}

// TestQoderMergeChunk_HugeIndexNoGrowth 反复喂巨值 index 不应膨胀。
func TestQoderMergeChunk_HugeIndexNoGrowth(t *testing.T) {
	acc := map[string]any{"tool_calls": []any{}}
	for n := 0; n < 100; n++ {
		qoderMergeChunk(qoderChunkWithToolIndex(1000000000, "f"), acc)
	}
	calls, _ := acc["tool_calls"].([]any)
	if len(calls) > maxQoderToolCallIdx+1 {
		t.Fatalf("tool_calls 膨胀到 %d，超过上限 %d", len(calls), maxQoderToolCallIdx+1)
	}
}

// TestQoderToolIndexInRange NaN/Inf 必须判为非法（避免未定义 int 转换当下标）。
func TestQoderToolIndexInRange(t *testing.T) {
	for _, v := range []any{math.NaN(), math.Inf(1), math.Inf(-1), -1, 65, 1000000000, "abc"} {
		if _, ok := qoderToolIndexInRange(v); ok {
			t.Fatalf("非法 index 被判为可用：%v", v)
		}
	}
	for i := 0; i <= maxQoderToolCallIdx; i++ {
		if got, ok := qoderToolIndexInRange(float64(i)); !ok || got != i {
			t.Fatalf("合法 index %d 未被接受：got=%d ok=%v", i, got, ok)
		}
	}
}
