package app

import (
	"encoding/json"
	"testing"
)

// TestStrPtrOfEffortJSONObject 前端 effort_json 传对象时要能落成 JSON 字符串
func TestStrPtrOfEffortJSONObject(t *testing.T) {
	got := strPtrOf(map[string]any{"effort_json": map[string]any{
		"options": []any{"low", "high"},
	}}, "effort_json")
	if got == nil {
		t.Fatal("对象形式的 effort_json 不应被丢弃")
	}
	var shape effortJSONShape
	if err := json.Unmarshal([]byte(*got), &shape); err != nil {
		t.Fatalf("落库字符串不是合法 JSON: %v", err)
	}
	if len(shape.Options) != 2 {
		t.Fatalf("档位数量不对: %v", shape.Options)
	}
}

// TestStrPtrOfStringAndMissing 字符串原样返回，缺失或 null 返回 nil
func TestStrPtrOfStringAndMissing(t *testing.T) {
	s := "hello"
	got := strPtrOf(map[string]any{"k": s}, "k")
	if got == nil || *got != s {
		t.Fatalf("字符串应原样返回: %v", got)
	}
	if strPtrOf(map[string]any{"k": nil}, "k") != nil {
		t.Fatal("null 应返回 nil")
	}
	if strPtrOf(map[string]any{}, "k") != nil {
		t.Fatal("缺失应返回 nil")
	}
}
