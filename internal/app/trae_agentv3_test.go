// Trae agent-v3 通道单测：加密可逆、请求体、带图回退、SSE 翻译。
package app

import (
	"crypto/aes"
	"crypto/cipher"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"io"
	"strings"
	"testing"
)

func traeA3TestCred() map[string]any {
	return map[string]any{
		"token":         "tok-test",
		"gateway":       "https://trae-api-cn.mchost.guru",
		"appId":         "6eefa01c-1036-4c7e-9ca5-d891f63bfcd8",
		"userId":        "823",
		"deviceId":      "1234567890123456",
		"deviceMachine": strings.Repeat("a", 64),
	}
}

func TestTraeA3EncryptDecryptRoundtrip(t *testing.T) {
	plain := `{"hello":"世界","n":1}`
	enc, pin, requestedAt, err := traeA3Encrypt(plain)
	if err != nil {
		t.Fatalf("encrypt: %v", err)
	}
	baseKey, _ := hex.DecodeString(traeA3BaseKeyHex)
	salt, err := hex.DecodeString(pin)
	if err != nil || len(salt) != 8 {
		t.Fatalf("bad pin %q: %v", pin, err)
	}
	key := append([]byte(nil), baseKey...)
	for i := 0; i < 8; i++ {
		key[i] ^= salt[i]
	}
	blob, err := base64.StdEncoding.DecodeString(enc)
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	nonce, sealed := blob[:12], blob[12:]
	block, _ := aes.NewCipher(key)
	gcm, _ := cipher.NewGCM(block)
	got, err := gcm.Open(nil, nonce, sealed, []byte(requestedAt))
	if err != nil {
		t.Fatalf("decrypt: %v", err)
	}
	if string(got) != plain {
		t.Fatalf("got %q want %q", got, plain)
	}
}

func TestTraeA3BuildTaskBody(t *testing.T) {
	a := &App{}
	cred := traeA3TestCred()
	body := map[string]any{
		"model": "deepseek-v4.1-flash-1214",
		"messages": []any{
			map[string]any{"role": "system", "content": "你是助手"},
			map[string]any{"role": "user", "content": "你好"},
		},
		"tools": []any{
			map[string]any{"type": "function", "function": map[string]any{
				"name": "echo", "description": "回显", "parameters": map[string]any{"type": "object"},
			}},
		},
	}
	up, err := a.traeA3BuildRequest(map[string]any{}, cred, body)
	if err != nil || up == nil {
		t.Fatalf("build: up=%v err=%v", up, err)
	}
	if up.URL != traeA3Origin+traeA3Path || up.A3 == nil {
		t.Fatalf("unexpected up: %+v", up)
	}
	if up.header("X-Request-Pin") == "" || up.header("X-Requested-At") == "" || up.header("User-Agent") != "TraeClient/TTNet" {
		t.Fatalf("headers missing: %+v", up.Headers)
	}
	// 密文用 pin 解出明文后核对关键字段
	plain := traeA3DecryptForTest(t, up)
	var m map[string]any
	if err := json.Unmarshal([]byte(plain), &m); err != nil {
		t.Fatalf("plain json: %v", err)
	}
	if m["agent_type"] != "solo_agent" || m["function"] != "solo_agent" || m["config_name"] != "deepseek-v4.1-flash-1214" {
		t.Fatalf("body fields: %v", m)
	}
	if !strings.Contains(m["query"].(string), "你好") {
		t.Fatalf("query missing prompt: %v", m["query"])
	}
	// available_tool_list 必须为 null：非 null 值会被上游判定 access_rejected [U002]
	// （2026-12-26 实测）；工具声明由 mcp_tool_list / mcp_tool_name 承载。
	if got, ok := m["available_tool_list"]; !ok || got != nil {
		t.Fatalf("available_tool_list must be null: %v", got)
	}
	names := m["mcp_tool_name"].(map[string]any)["client"].([]any)
	if len(names) != 1 || names[0] != "echo" {
		t.Fatalf("mcp_tool_name: %v", names)
	}
	if !up.A3.Allowed["echo"] {
		t.Fatalf("allowed: %v", up.A3.Allowed)
	}
	rules := m["raw_rules"].([]any)
	if len(rules) != 1 || rules[0].(map[string]any)["content"] != "你是助手" {
		t.Fatalf("raw_rules: %v", rules)
	}
}

// agent-v3 不认数值思考预算：即使请求体带 thinking_token_budget，明文也不得下发该字段。
func TestTraeA3BuildTaskBodyDropsThinkBudget(t *testing.T) {
	a := &App{}
	cred := traeA3TestCred()
	body := map[string]any{
		"model":                 "deepseek-v4.1-flash-1214",
		"messages":              []any{map[string]any{"role": "user", "content": "你好"}},
		"thinking_token_budget": 3000,
	}
	up, err := a.traeA3BuildRequest(map[string]any{}, cred, body)
	if err != nil || up == nil {
		t.Fatalf("build: up=%v err=%v", up, err)
	}
	var m map[string]any
	if err := json.Unmarshal([]byte(traeA3DecryptForTest(t, up)), &m); err != nil {
		t.Fatalf("plain json: %v", err)
	}
	if _, ok := m["thinking_token_budget"]; ok {
		t.Fatalf("agent-v3 明文不应带思考预算：%v", m["thinking_token_budget"])
	}
}

// 旧通道已移除：即使源里残留 trae_legacy=1，也必须走 agent-v3，只发档位不发预算。
func TestTraeBuildRequestAlwaysAgentV3(t *testing.T) {
	a := &App{}
	cred := traeA3TestCred()
	src := map[string]any{"protocol": "trae", "trae_legacy": 1}
	body := map[string]any{
		"model":                 "deepseek-v4.1-flash-1214",
		"messages":              []any{map[string]any{"role": "user", "content": "你好"}},
		"reasoning_effort":      "low",
		"thinking_token_budget": 3000,
	}
	up, err := a.TraeBuildRequest(src, cred, body, true)
	if err != nil || up == nil {
		t.Fatalf("build: up=%v err=%v", up, err)
	}
	if up.A3 == nil {
		t.Fatalf("旧通道已移除，应始终走 agent-v3")
	}
	var m map[string]any
	if err := json.Unmarshal([]byte(traeA3DecryptForTest(t, up)), &m); err != nil {
		t.Fatalf("plain json: %v", err)
	}
	if got := m["reasoning_effort_level"]; got != "light" {
		t.Fatalf("agent-v3 明文应带档位 light，实际 %v", got)
	}
	if _, ok := m["thinking_token_budget"]; ok {
		t.Fatalf("agent-v3 明文不应带思考预算：%v", m["thinking_token_budget"])
	}
}

// 客户端各种思考写法进入 agent-v3 后，明文档位必须落在原生三档，且不带预算。
func TestTraeA3EffortNormalizedToNativeLevels(t *testing.T) {
	a := &App{}
	cred := traeA3TestCred()
	cases := []struct {
		name string
		body map[string]any
		want string
	}{
		{"reasoning_effort=xhigh", map[string]any{"reasoning_effort": "xhigh"}, "extra_high"},
		{"reasoning.effort=minimal", map[string]any{"reasoning": map[string]any{"effort": "minimal"}}, "light"},
		{"thinking.effort=max", map[string]any{"thinking": map[string]any{"effort": "max"}}, "extra_high"},
		{"thinking.type=enabled 仅开关", map[string]any{"thinking": map[string]any{"type": "enabled"}}, "light"},
		{"enable_thinking=false 关不掉退最低档", map[string]any{"enable_thinking": false}, "light"},
		{"output_config.effort=high", map[string]any{"output_config": map[string]any{"effort": "high"}}, "high"},
	}
	for _, c := range cases {
		body := map[string]any{
			"model":    "deepseek-v4.1-flash-1214",
			"messages": []any{map[string]any{"role": "user", "content": "你好"}},
		}
		for k, v := range c.body {
			body[k] = v
		}
		up, err := a.traeA3BuildRequest(map[string]any{}, cred, body)
		if err != nil || up == nil {
			t.Fatalf("%s: build: up=%v err=%v", c.name, up, err)
		}
		var m map[string]any
		if err := json.Unmarshal([]byte(traeA3DecryptForTest(t, up)), &m); err != nil {
			t.Fatalf("%s: plain json: %v", c.name, err)
		}
		got := strOf(m, "reasoning_effort_level")
		if got != c.want {
			t.Fatalf("%s: 期望档位 %q，实际 %q", c.name, c.want, got)
		}
		if !traeNativeLevels[got] {
			t.Fatalf("%s: 档位 %q 不在原生三档内", c.name, got)
		}
	}
}

func traeA3DecryptForTest(t *testing.T, up *UpstreamRequest) string {
	t.Helper()
	out := traeA3Decrypt(string(up.Payload), up.header("X-Request-Pin"), up.header("X-Requested-At"))
	if out == nil {
		t.Fatalf("decrypt failed")
	}
	return string(out)
}

func TestTraeA3DecryptRoundtripAndMeta(t *testing.T) {
	plain := `{"a":1,"msg":"你好"}`
	enc, pin, requestedAt, err := traeA3Encrypt(plain)
	if err != nil {
		t.Fatalf("encrypt: %v", err)
	}
	if got := traeA3Decrypt(enc, pin, requestedAt); string(got) != plain {
		t.Fatalf("roundtrip: got %q want %q", got, plain)
	}
	// 参数不对/被篡改时必须解不出（返回 nil，调用方保留密文）
	if got := traeA3Decrypt(enc, pin, requestedAt+"x"); got != nil {
		t.Fatalf("wrong AAD should fail: %q", got)
	}
	if got := traeA3Decrypt(enc, "deadbeefdeadbeef", requestedAt); got != nil {
		t.Fatalf("wrong pin should fail: %q", got)
	}
	if got := traeA3Decrypt("not-base64", pin, requestedAt); got != nil {
		t.Fatalf("bad input should fail: %q", got)
	}
}

func TestTraeA3ImageCurrentTurnRejected(t *testing.T) {
	a := &App{}
	cred := traeA3TestCred()
	img := map[string]any{"type": "image_url", "image_url": map[string]any{"url": "https://example.com/a.png"}}
	body := map[string]any{
		"model": "m",
		"messages": []any{
			map[string]any{"role": "user", "content": []any{img}},
		},
	}
	if up, err := a.traeA3BuildRequest(map[string]any{}, cred, body); up != nil || err == nil {
		t.Fatalf("image turn must be rejected: up=%v err=%v", up, err)
	}
	// 历史轮图片 + 当前轮是工具结果 → 仍可走新通道（历史图替换占位）
	hist := map[string]any{
		"model": "m",
		"messages": []any{
			map[string]any{"role": "user", "content": []any{img}},
			map[string]any{"role": "assistant", "content": "", "tool_calls": []any{
				map[string]any{"id": "c1", "type": "function", "function": map[string]any{"name": "echo", "arguments": "{}"}},
			}},
			map[string]any{"role": "tool", "tool_call_id": "c1", "content": "ok"},
		},
	}
	if up, err := a.traeA3BuildRequest(map[string]any{}, cred, hist); err != nil || up == nil {
		t.Fatalf("historical image should use agent-v3: up=%v err=%v", up, err)
	}
}

func TestTraeA3TranslateThoughtAndUsage(t *testing.T) {
	raw := "event: agent_identity\ndata: {\"x\":1}\n\n" +
		"event: thought\ndata: {\"thought\":\"你好\",\"reasoning_content\":\"\"}\n\n" +
		"event: token_usage\ndata: {\"prompt_tokens\":10,\"completion_tokens\":2,\"total_tokens\":12}\n\n" +
		"event: turn_completion\ndata: {\"finish_reason\":\"end_turn\",\"task_completion\":true}\n\n"
	legacy := traeA3TranslateAll(raw, nil)
	if !strings.Contains(legacy, "event: output") || !strings.Contains(legacy, "你好") ||
		!strings.Contains(legacy, "event: token_usage") || !strings.Contains(legacy, "event: done") {
		t.Fatalf("legacy translation: %s", legacy)
	}
	completion := string(TraeCompletionFromSSE(legacy, "m"))
	if !strings.Contains(completion, "你好") || !strings.Contains(completion, "12") {
		t.Fatalf("aggregate: %s", completion)
	}
	// 流式包装器与整段翻译结果一致
	r := newTraeA3StreamReader(io.NopCloser(strings.NewReader(raw)), nil)
	out, err := io.ReadAll(r)
	if err != nil {
		t.Fatalf("stream read: %v", err)
	}
	if !strings.Contains(string(out), "你好") {
		t.Fatalf("stream out: %s", out)
	}
}

func TestTraeA3TranslateToolCallRunMCP(t *testing.T) {
	raw := "event: tool_call\ndata: {\"toolcall_id\":\"tc1\",\"tool_name\":\"run_mcp\",\"arguments\":{\"tool_name\":\"client_echo\",\"args\":\"{\\\"text\\\":\\\"hi\\\"}\"}}\n\n" +
		"event: turn_completion\ndata: {\"finish_reason\":\"tool_use\",\"task_completion\":true}\n\n"
	legacy := traeA3TranslateAll(raw, map[string]bool{"echo": true})
	if !strings.Contains(legacy, `"name":"echo"`) || !strings.Contains(legacy, `tool_calls`) {
		t.Fatalf("tool legacy: %s", legacy)
	}
	completion := string(TraeCompletionFromSSE(legacy, "m"))
	var parsed map[string]any
	if err := json.Unmarshal([]byte(completion), &parsed); err != nil {
		t.Fatalf("completion json: %v (%s)", err, completion)
	}
	choices := parsed["choices"].([]any)
	msg := choices[0].(map[string]any)["message"].(map[string]any)
	calls := msg["tool_calls"].([]any)
	fn := calls[0].(map[string]any)["function"].(map[string]any)
	if fn["name"] != "echo" || !strings.Contains(fn["arguments"].(string), "hi") {
		t.Fatalf("tool call: %v", fn)
	}
}

// 仅思考链、无正文、task_completion=false：报“仅思考”错误并保留用量，
// 不再把错误文案拼进已输出的思考内容里。
func TestTraeA3ReasoningOnlyTermination(t *testing.T) {
	raw := "event: thought\ndata: {\"thought\":\"\",\"reasoning_content\":\"先想想\"}\n\n" +
		"event: token_usage\ndata: {\"prompt_tokens\":10,\"completion_tokens\":5,\"total_tokens\":15}\n\n" +
		"event: turn_completion\ndata: {\"finish_reason\":\"stop\",\"task_completion\":false}\n\n"
	legacy := traeA3TranslateAll(raw, nil)
	if !strings.Contains(legacy, "thinking content") || strings.Contains(legacy, "no content") {
		t.Fatalf("reasoning-only error: %s", legacy)
	}
	if !strings.Contains(legacy, "token_usage") {
		t.Fatalf("usage should be flushed on reasoning-only termination: %s", legacy)
	}
	conv := NewTraeStreamConverter("deepseek-v4.1-flash-1214")
	for _, line := range strings.Split(legacy, "\n") {
		conv.Feed(line)
	}
	if msg := conv.SSEError(); !strings.Contains(msg, "thinking content") {
		t.Fatalf("sseErr = %q", msg)
	}
	if out := conv.Finish(); strings.Contains(out, "[上游提示]") {
		t.Fatalf("reasoning-only must not append hint into content: %s", out)
	}
	// 有正文时出错仍保留可见提示
	conv2 := NewTraeStreamConverter("m")
	for _, line := range strings.Split("event: output\ndata: {\"response\":\"部分正文\"}\n\n"+
		"event: error\ndata: {\"message\":\"boom\"}\n\n", "\n") {
		conv2.Feed(line)
	}
	if out := conv2.Finish(); !strings.Contains(out, "[上游提示]") {
		t.Fatalf("partial answer should keep hint: %s", out)
	}
}

func TestTraeA3TranslateError4011(t *testing.T) {
	raw := "event: error\ndata: {\"code\":4011,\"message\":\"We're sorry, your requests have exceeded the rate limit\"}\n\n"
	legacy := traeA3TranslateAll(raw, nil)
	conv := NewTraeStreamConverter("m")
	for _, line := range strings.Split(legacy, "\n") {
		conv.Feed(line)
	}
	if msg := conv.SSEError(); !strings.Contains(msg, "4011") || !strings.Contains(msg, "exceeded the rate limit") {
		t.Fatalf("sseErr = %q", msg)
	}
}

// 工具分片：首帧带名无 id、后帧补 id（别名 toolcall_name）；只带参数的分片并入最近槽位。
func TestTraeA3ToolCallFragmentMerge(t *testing.T) {
	raw := "event: tool_call\ndata: {\"toolcall_name\":\"client_echo\",\"arguments\":\"{\\\"text\\\":\\\"h\\\"}\"}\n\n" +
		"event: tool_call\ndata: {\"toolcall_id\":\"tc9\",\"arguments\":\"{\\\"text\\\":\\\"hi\\\"}\"}\n\n" +
		"event: turn_completion\ndata: {\"finish_reason\":\"tool_use\",\"task_completion\":true}\n\n"
	legacy := traeA3TranslateAll(raw, map[string]bool{"echo": true})
	var call map[string]any
	for _, line := range strings.Split(legacy, "\n") {
		if strings.HasPrefix(line, "data: ") && strings.Contains(line, "tool_calls") {
			var ev map[string]any
			_ = json.Unmarshal([]byte(strings.TrimPrefix(line, "data: ")), &ev)
			calls, _ := ev["tool_calls"].([]any)
			if len(calls) > 0 {
				call, _ = calls[0].(map[string]any)
			}
		}
	}
	if call == nil {
		t.Fatalf("missing tool_call event: %s", legacy)
	}
	if call["id"] != "tc9" {
		t.Fatalf("fragment should adopt later id, got %v", call["id"])
	}
	fn := call["function"].(map[string]any)
	if fn["name"] != "echo" || !strings.Contains(fn["arguments"].(string), "hi") {
		t.Fatalf("merged call: %v", fn)
	}
}

// 用量合并：数值取最大不回落；缓存命中不超过 prompt；turn_completion 里嵌套 usage 也参与合并。
func TestTraeA3UsageMergeMaxAndCacheCap(t *testing.T) {
	usage := map[string]any{}
	traeA3MergeUsage(usage, map[string]any{"prompt_tokens": 20, "completion_tokens": 5, "cache_read_input_tokens": 10})
	traeA3MergeUsage(usage, map[string]any{"usage": map[string]any{"prompt_tokens": 18, "completion_tokens": 2, "cache_read_input_tokens": 30}})
	if got := intOf(usage, "prompt_tokens"); got != 20 {
		t.Fatalf("prompt_tokens should keep max 20, got %d", got)
	}
	if got := intOf(usage, "completion_tokens"); got != 5 {
		t.Fatalf("completion_tokens should keep max 5, got %d", got)
	}
	if got := intOf(usage, "cache_read_input_tokens"); got != 20 {
		t.Fatalf("cache hit should be capped at prompt 20, got %d", got)
	}
	raw := "event: token_usage\ndata: {\"prompt_tokens\":10,\"completion_tokens\":5}\n\n" +
		"event: turn_completion\ndata: {\"finish_reason\":\"end_turn\",\"task_completion\":true,\"usage\":{\"completion_tokens\":7}}\n\n" +
		"event: thought\ndata: {\"thought\":\"ok\",\"reasoning_content\":\"\"}\n\n"
	legacy := traeA3TranslateAll(raw, nil)
	if !strings.Contains(legacy, "\"completion_tokens\":7") {
		t.Fatalf("turn_completion usage should merge: %s", legacy)
	}
	// camelCase 别名（reasoningTokens / cacheReadInputTokens / promptTokens）也要归一并参与缓存上限
	def := map[string]any{}
	traeA3MergeUsage(def, map[string]any{"promptTokens": 12, "outputTokens": 3, "cacheReadInputTokens": 20})
	if got := intOf(def, "prompt_tokens"); got != 12 {
		t.Fatalf("promptTokens should map to prompt_tokens, got %d", got)
	}
	if got := intOf(def, "cache_read_input_tokens"); got != 12 {
		t.Fatalf("camelCase cache read should be capped at prompt 12, got %d", got)
	}
}

// task_completion=false 且已有正文：以 finish_reason=length 收尾，客户端知道回答被截断
func TestTraeA3IncompleteWithTextMapsToLength(t *testing.T) {
	raw := "event: thought\ndata: {\"thought\":\"thinking\"}\n\n" +
		"event: output\ndata: {\"response\":\"partial answer\"}\n\n" +
		"event: turn_completion\ndata: {\"finish_reason\":\"stop\",\"task_completion\":false}\n\n"
	legacy := traeA3TranslateAll(raw, nil)
	if !strings.Contains(legacy, "partial answer") {
		t.Fatalf("text should be delivered: %s", legacy)
	}
	if !strings.Contains(legacy, "\"finish_reason\":\"length\"") {
		t.Fatalf("incomplete task with text should finish as length: %s", legacy)
	}
}
