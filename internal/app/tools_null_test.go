// 上游请求体「空值清理」回归测试。
//
// 线上事故（2026-11-22，AMD 源 / DeepSeek-V4.1-Flash）：
//
//	400 {"success":false,"error":{"issues":[{"code":"invalid_type",
//	     "expected":"array","received":"null","path":["tools"],
//	     "message":"Expected array, received null"}],"name":"ZodError"}}
//
// 根因：客户端把「没有工具」写成 "tools": null，而 prepare.go 的条件是
// `ok && tools != nil` —— 键存在但值为 null 时整段被跳过，null 原样发给上游。
// 严格校验的上游（Zod/JSON-Schema 声明 array 类型）直接 400。
//
// 修法有两层，测试也分两层：
//  1. prepare.go 的 tools 归一化把 null 删掉（对症）
//  2. BuildRequest 出口 StripNullFields 统一兜底（防遗漏，其它字段同样受益）
package app

import (
	"encoding/json"
	"strings"
	"testing"
)

// TestPrepareUpstream_ToolsNull 客户端显式发 tools:null 时必须删掉该字段
func TestPrepareUpstream_ToolsNull(t *testing.T) {
	a := testApp(t)
	src := map[string]any{"id": 72, "protocol": "openai", "models": `["DeepSeek-V4.1-Flash"]`}
	c := &Client{KeyID: 1, Key: map[string]any{}}

	body := map[string]any{
		"model":    "DeepSeek-V4.1-Flash",
		"messages": []any{map[string]any{"role": "user", "content": "hi"}},
		"tools":    nil, // SDK 在无工具时的常见写法
	}
	out := a.PrepareUpstreamRequest(body, src, "DeepSeek-V4.1-Flash", c)
	if v, has := out["tools"]; has {
		t.Fatalf("tools:null 必须被删除，实际仍在且值为 %#v（AMD 这类上游会 400）", v)
	}
}

// TestPrepareUpstream_ToolsEmptyAndInvalid 空数组/空对象/非法类型都不该发出去
func TestPrepareUpstream_ToolsEmptyAndInvalid(t *testing.T) {
	a := testApp(t)
	src := map[string]any{"id": 1, "protocol": "openai"}
	c := &Client{KeyID: 1, Key: map[string]any{}}

	cases := []struct {
		name  string
		tools any
	}{
		{"空数组", []any{}},
		{"空对象", map[string]any{}},
		{"字符串（非法类型）", "not-a-tool-list"},
		{"数字（非法类型）", 123},
	}
	for _, cs := range cases {
		body := map[string]any{
			"model":    "m",
			"messages": []any{map[string]any{"role": "user", "content": "hi"}},
			"tools":    cs.tools,
		}
		out := a.PrepareUpstreamRequest(body, src, "m", c)
		if v, has := out["tools"]; has {
			t.Errorf("%s：无效 tools 不该发往上游，实际还在（值 %#v）", cs.name, v)
		}
	}
}

// TestPrepareUpstream_ToolsValidKept 合法的 tools 必须原样保留下来（别改坏正常路径）
func TestPrepareUpstream_ToolsValidKept(t *testing.T) {
	a := testApp(t)
	src := map[string]any{"id": 1, "protocol": "openai"}
	c := &Client{KeyID: 1, Key: map[string]any{}}

	body := map[string]any{
		"model":    "m",
		"messages": []any{map[string]any{"role": "user", "content": "hi"}},
		"tools": []any{map[string]any{
			"type": "function",
			"function": map[string]any{
				"name":        "get_weather",
				"description": "查天气",
			},
		}},
	}
	out := a.PrepareUpstreamRequest(body, src, "m", c)
	list, ok := out["tools"].([]any)
	if !ok || len(list) != 1 {
		t.Fatalf("合法 tools 应被保留为 1 项数组，实际 %#v", out["tools"])
	}
	// parameters 缺失时必须补成合法 schema（上游校验要求 object）
	fn := list[0].(map[string]any)["function"].(map[string]any)
	if fn["parameters"] == nil {
		t.Error("parameters 缺失时应补成合法 schema，不能留空")
	}
}

// TestBuildRequest_StripsTopLevelNull 出口兜底：任何顶层 null 字段都不该发上游
//
// 这层保证「别人以后再漏一个字段」也不会重演 400——
// 只测 tools 是不够的，事故的本质是「顶层 null 会被严格校验拒绝」。
func TestBuildRequest_StripsTopLevelNull(t *testing.T) {
	a := testApp(t)
	src := map[string]any{
		"id":       72,
		"protocol": "openai",
		"base_url": "https://example.com/v1/chat/completions",
	}

	body := map[string]any{
		"model":            "m",
		"messages":         []any{map[string]any{"role": "user", "content": "hi"}},
		"tools":            nil,
		"tool_choice":      nil,
		"stop":             nil,
		"stream_options":   nil,
		"parallel_tool_calls": nil,
		"temperature":      0.7, // 有值的必须保留
	}
	up, err := a.BuildRequest(src, "sk-test", body, false)
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	var sent map[string]any
	if err := json.Unmarshal(up.Payload, &sent); err != nil {
		t.Fatalf("payload 不是合法 JSON: %v", err)
	}
	for _, k := range []string{"tools", "tool_choice", "stop", "stream_options", "parallel_tool_calls"} {
		if v, has := sent[k]; has {
			t.Errorf("字段 %q 不应出现在发往上游的请求里，实际值为 %#v", k, v)
		}
	}
	if _, has := sent["temperature"]; !has {
		t.Error("temperature 有值时必须保留（清理只能动 null）")
	}
	// 原始 payload 文本里不该出现 "null" 形式的顶层字段
	if strings.Contains(string(up.Payload), `"tools":null`) {
		t.Error("请求体里仍有 \"tools\":null")
	}
}

// TestStripNullFields_NestedUntouched 只清顶层：嵌套 null 有语义，不能动
func TestStripNullFields_NestedUntouched(t *testing.T) {
	body := map[string]any{
		"tools": nil,
		"messages": []any{
			// assistant 的 content=null 表示「只调工具、没有说话内容」，语义必须保留
			map[string]any{"role": "assistant", "content": nil, "tool_calls": []any{}},
		},
	}
	out := StripNullFields(body)
	if _, has := out["tools"]; has {
		t.Error("顶层 null 应被删除")
	}
	msgs := out["messages"].([]any)
	m0 := msgs[0].(map[string]any)
	if _, has := m0["content"]; !has {
		t.Error("嵌套 content:null 有语义，不应被清理")
	}
}
