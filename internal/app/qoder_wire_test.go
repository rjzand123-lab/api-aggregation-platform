package app

import (
	"encoding/json"
	"strings"
	"testing"
)

// Qoder wire 报文回归：agent 请求（含 tool_calls/tool 消息）必须被翻译成
// qoder 上游接受的结构（对齐 dsh-provider-qoder / our-free-model）。
func TestQoderWireMessagesToolFlow(t *testing.T) {
	msgs := []any{
		map[string]any{"role": "system", "content": "You are a coding agent."},
		map[string]any{"role": "user", "content": "读文件"},
		map[string]any{"role": "assistant", "content": nil, "tool_calls": []any{
			map[string]any{"id": "call_1", "type": "function", "function": map[string]any{
				"name": "read_file", "arguments": `{"path":"a"}`,
			}},
		}},
		map[string]any{"role": "tool", "tool_call_id": "call_1", "content": "文件内容"},
		map[string]any{"role": "assistant", "content": "", "reasoning_content": "思考"},
		map[string]any{"role": "user", "content": []any{map[string]any{"type": "text", "text": "继续"}}},
	}
	out, sys, lastUser := qoderWireMessages(msgs, true)
	if len(out) != 6 {
		t.Fatalf("消息条数应为 6（仅思考的 assistant 保留为空格 content），实际 %d: %#v", len(out), out)
	}
	asst := out[2].(map[string]any)
	if asst["content"] != " " {
		t.Fatalf("assistant 空 content 必须归一为空格，实际 %#v", asst["content"])
	}
	if _, ok := asst["tool_calls"].([]any); !ok {
		t.Fatalf("assistant 应保留 tool_calls")
	}
	toolMsg := out[3].(map[string]any)
	if toolMsg["role"] != "tool" || toolMsg["tool_call_id"] != "call_1" {
		t.Fatalf("tool 消息应保留 role/tool_call_id: %#v", toolMsg)
	}
	if len(sys) != 1 || sys[0].(map[string]any)["text"] != "You are a coding agent." {
		t.Fatalf("system 需单独提成 parts: %#v", sys)
	}
	last := out[5].(map[string]any)
	if last["role"] != "user" || last["content"] != "继续" {
		t.Fatalf("用户 content 数组应拼成字符串: %#v", last)
	}
	if lastUser != "继续" {
		t.Fatalf("lastUser=%q", lastUser)
	}
}

func TestQoderWireSanitizeToolArgs(t *testing.T) {
	cases := []struct{ in, want string }{
		{`{"a":1}`, `{"a":1}`},
		{`  {"a":1}  `, `{"a":1}`},
		{`not json`, `{}`},
		{`[1,2]`, `{}`},
		{`null`, `{}`},
		{`""`, `{}`},
	}
	for _, c := range cases {
		if got := qoderWireSanitizeArgs(c.in); got != c.want {
			t.Fatalf("sanitize(%q)=%q want %q", c.in, got, c.want)
		}
	}
	if got := qoderWireSanitizeArgs(nil); got != `{}` {
		t.Fatalf("nil args=%q", got)
	}
}

func TestQoderWireParamsDefaults(t *testing.T) {
	params, reasoning := qoderWireParams(nil, nil, map[string]any{"model": "dfmodel"}, "dfmodel")
	if params["max_tokens"] != qoderWireDefaultMaxTokens {
		t.Fatalf("缺省 max_tokens 应为 %d，实际 %v", qoderWireDefaultMaxTokens, params["max_tokens"])
	}
	if params["enable_thinking"] != false || reasoning {
		t.Fatalf("默认不开思考: %#v reasoning=%v", params, reasoning)
	}
	params, reasoning = qoderWireParams(nil, nil, map[string]any{
		"max_tokens": 99, "reasoning_effort": "low", "context_length": 200000,
	}, "dfmodel")
	if params["max_tokens"] != 99 || params["reasoning_effort"] != "low" || params["context_length"] != 200000 {
		t.Fatalf("显式参数应透传: %#v", params)
	}
	if params["enable_thinking"] != true || !reasoning {
		t.Fatalf("reasoning_effort 应开启思考: %#v", params)
	}
	params, _ = qoderWireParams(nil, nil, map[string]any{"reasoning_effort": "bogus"}, "dfmodel")
	if _, ok := params["reasoning_effort"]; ok {
		t.Fatalf("非法 effort 不应下发: %#v", params)
	}
}

func TestQoderWireSessionAndTask(t *testing.T) {
	body := map[string]any{"model": "dfmodel", "messages": []any{
		map[string]any{"role": "system", "content": "编码助手"},
		map[string]any{"role": "user", "content": "修复 bug"},
	}}
	s1 := qoderWireSessionID(nil, body)
	s2 := qoderWireSessionID(&QoderCredential{MachineID: "m", UID: "u"}, body)
	if len(s1) != 36 || len(s2) != 36 || s1 == s2 {
		t.Fatalf("session_id 应为 UUID 形状且带账号隔离: %q %q", s1, s2)
	}
	p1 := qoderWirePayload(nil, nil, nil, body, "dfmodel", "", "cn")
	p2 := qoderWirePayload(nil, nil, nil, body, "dfmodel", "", "cn")
	if p1["session_id"] != p2["session_id"] {
		t.Fatalf("同一对话 session_id 应稳定")
	}
	if p1["request_set_id"] != p2["request_set_id"] {
		t.Fatalf("同一轮任务 request_set_id 应稳定: %v %v", p1["request_set_id"], p2["request_set_id"])
	}
	if p1["request_id"] == p2["request_id"] {
		t.Fatalf("request_id 每次必须新")
	}
	if p2["business"].(map[string]any)["stage"] != "processing" {
		t.Fatalf("第二轮任务应处于 processing")
	}
	p3 := qoderWirePayload(nil, nil, nil, body, "dfmodel", "fixed-set-id", "cn")
	if p3["request_set_id"] != "fixed-set-id" {
		t.Fatalf("应沿用显式 request_set_id")
	}
	if p3["parameters"].(map[string]any)["max_tokens"] != qoderWireDefaultMaxTokens {
		t.Fatalf("排队重试也应带 max_tokens")
	}
}

func TestQoderWirePayloadShape(t *testing.T) {
	body := map[string]any{
		"model": "dfmodel",
		"messages": []any{
			map[string]any{"role": "system", "content": "sys"},
			map[string]any{"role": "user", "content": "hi"},
		},
		"tools": []any{map[string]any{"type": "function", "function": map[string]any{
			"name": "t1", "description": "d", "parameters": map[string]any{"type": "object"},
		}}},
	}
	p := qoderWirePayload(nil, nil, nil, body, "dfmodel", "", "cn")
	raw, err := json.Marshal(p)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), `"content":null`) {
		t.Fatalf("不应包含 null content: %s", raw)
	}
	for _, k := range []string{"request_id", "request_set_id", "chat_record_id", "session_id", "parameters", "model_config", "business"} {
		if p[k] == nil {
			t.Fatalf("缺少字段 %s", k)
		}
	}
	mc := p["model_config"].(map[string]any)
	if mc["max_output_tokens"] != qoderWireDefaultMaxTokens {
		t.Fatalf("model_config.max_output_tokens 应同步 max_tokens: %#v", mc)
	}
}
