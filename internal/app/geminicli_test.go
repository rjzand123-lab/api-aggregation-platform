package app

// Gemini CLI / iFlow / Qwen Code 三个反代协议的单元测试。
//
// 期望值均来自 PHP 侧实测输出（require common/*.php 后 json_encode 生成），
// 不是凭记忆写的——这样「Go 与 PHP 行为一致」才是可验证的。
//
// 覆盖重点：
//   - Gemini JSON Schema 白名单清洗（type 大写、enum 只留字符串、null→nullable）
//   - Gemini messages→contents（system 抽取、同角色合并、tool_calls 往返、data: 图片内联）
//   - Gemini 响应信封解包 / usage / finish_reason 映射 / 流式增量
//   - iFlow 应用层错误信封（HTTP 200 + {"status":"434"}）
//   - Qwen / iFlow 凭据解析与 UA 身份头

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

func TestGeminiCleanSchema(t *testing.T) {
	schema := map[string]any{
		"type": "object",
		"properties": map[string]any{
			// 联合类型含 null → nullable:true + type 取第一个非 null 并大写
			"a": map[string]any{"type": []any{"string", "null"}, "description": "d", "default": "x"},
			// enum 里的非字符串元素被丢弃
			"b": map[string]any{"type": "integer", "enum": []any{"1", "2", 3}},
		},
		"required": []any{"a"},
		// additionalProperties 不在 7 个白名单内 → 被剔除
		"additionalProperties": false,
	}
	got := GeminiCleanSchema(schema)
	// 期望值来自 PHP geminicli_clean_schema()（语义比较：JSON 键顺序无关）
	want := map[string]any{
		"type": "OBJECT",
		"properties": map[string]any{
			"a": map[string]any{"nullable": true, "type": "STRING", "description": "d"},
			"b": map[string]any{"type": "INTEGER", "enum": []any{"1", "2"}},
		},
		"required": []any{"a"},
	}
	gotNorm := normalizeJSON(got)
	if !reflect.DeepEqual(gotNorm, normalizeJSON(want)) {
		t.Errorf("\n got=%#v\nwant=%#v", gotNorm, want)
	}
	// 白名单外的关键字必须被剔除
	gm, _ := got.(map[string]any)
	if _, ok := gm["additionalProperties"]; ok {
		t.Error("additionalProperties 不在白名单内，应被剔除")
	}
}

func TestGeminiToolDeclarations(t *testing.T) {
	schema := map[string]any{
		"type":       "object",
		"properties": map[string]any{"a": map[string]any{"type": "string"}},
		"required":   []any{"a"},
	}
	tools := []any{map[string]any{
		"type": "function",
		"function": map[string]any{
			"name": "f1", "description": "d1", "parameters": schema,
		},
	}}
	got := GeminiToolDeclarations(tools)
	if got == nil {
		t.Fatal("应返回 functionDeclarations")
	}
	// 结构： [{functionDeclarations:[{name,description,parametersJsonSchema}]}]
	outer, _ := got[0].(map[string]any)
	decls, _ := outer["functionDeclarations"].([]any)
	if len(decls) != 1 {
		t.Fatalf("declarations 数 = %d", len(decls))
	}
	d, _ := decls[0].(map[string]any)
	if strOf(d, "name") != "f1" || strOf(d, "description") != "d1" {
		t.Errorf("名字/描述错误: %+v", d)
	}
	// 字段名必须是 parametersJsonSchema（不是 parameters）
	if _, ok := d["parametersJsonSchema"]; !ok {
		t.Error("字段名应为 parametersJsonSchema")
	}
	// 无工具时返回 nil（空数组上游会报 Improperly formed request）
	if GeminiToolDeclarations([]any{}) != nil {
		t.Error("空 tools 应返回 nil")
	}
	if GeminiToolDeclarations(nil) != nil {
		t.Error("nil tools 应返回 nil")
	}
}

func TestGeminiMessagesToContents(t *testing.T) {
	msgs := []any{
		map[string]any{"role": "system", "content": "你是助手"},
		map[string]any{"role": "user", "content": "第一问"},
		map[string]any{
			"role": "assistant", "content": "第一答",
			"tool_calls": []any{map[string]any{
				"id": "c1", "type": "function",
				"function": map[string]any{"name": "f1", "arguments": `{"x":1}`},
			}},
		},
		map[string]any{"role": "tool", "tool_call_id": "c1", "content": "ok"},
		map[string]any{"role": "user", "content": []any{
			map[string]any{"type": "text", "text": "看图"},
			map[string]any{"type": "image_url", "image_url": map[string]any{"url": "data:image/png;base64,AAA"}},
		}},
	}
	conv := GeminiMessagesToContents(msgs)

	// system 被抽成 systemInstruction，不进 contents
	if conv.SystemInstruction == nil {
		t.Fatal("systemInstruction 不应为空")
	}
	b, _ := json.Marshal(conv)
	// 期望值来自 PHP geminicli_messages_to_contents()（语义比较）
	want := map[string]any{
		"contents": []any{
			map[string]any{"role": "user", "parts": []any{map[string]any{"text": "第一问"}}},
			map[string]any{"role": "model", "parts": []any{
				map[string]any{"text": "第一答"},
				map[string]any{"functionCall": map[string]any{
					"name": "f1", "args": map[string]any{"x": float64(1)}, "id": "c1",
				}},
			}},
			map[string]any{"role": "user", "parts": []any{
				map[string]any{"functionResponse": map[string]any{
					"name": "f1", "response": map[string]any{"result": "ok"},
				}},
				map[string]any{"text": "看图"},
				map[string]any{"inlineData": map[string]any{"mimeType": "image/png", "data": "AAA"}},
			}},
		},
		"systemInstruction": map[string]any{"parts": []any{map[string]any{"text": "你是助手"}}},
	}
	gotNorm := normalizeJSON(conv)
	if !reflect.DeepEqual(gotNorm, normalizeJSON(want)) {
		t.Errorf("\n got=%#v\nwant=%#v", gotNorm, want)
	}
	// tool 结果的 functionResponse.name 必须由 tool_call_id 回填成 f1（不是 c1）
	if !strings.Contains(string(b), `"name":"f1","response"`) {
		t.Error("functionResponse.name 未回填")
	}
}

func TestGeminiMessagesSkipsExternalImage(t *testing.T) {
	// 外链图片不下发（上游要求内联字节，抓外链是另一件事）
	conv := GeminiMessagesToContents([]any{map[string]any{
		"role": "user",
		"content": []any{
			map[string]any{"type": "text", "text": "看"},
			map[string]any{"type": "image_url", "image_url": map[string]any{"url": "https://example.com/a.png"}},
		},
	}})
	b, _ := json.Marshal(conv.Contents)
	if strings.Contains(string(b), "inlineData") {
		t.Errorf("外链图片不应内联: %s", b)
	}
	if !strings.Contains(string(b), `"看"`) {
		t.Errorf("文本应保留: %s", b)
	}
}

func TestGeminiUnwrap(t *testing.T) {
	// 有 response 信封 → 拆
	j := map[string]any{"response": map[string]any{"candidates": []any{}}}
	if got := GeminiUnwrap(j); got == nil {
		t.Error("应解开 response 信封")
	}
	// 无信封但本身是 Gemini 响应 → 原样
	for _, k := range []string{"candidates", "usageMetadata", "promptFeedback"} {
		j := map[string]any{k: []any{}}
		if GeminiUnwrap(j) == nil {
			t.Errorf("含 %s 时应原样返回", k)
		}
	}
	// 都不是 → nil
	if GeminiUnwrap(map[string]any{"foo": 1}) != nil {
		t.Error("无关对象应返回 nil")
	}
}

func TestGeminiFinishReason(t *testing.T) {
	cases := []struct{ fr, want string }{
		{"STOP", "stop"},
		{"MAX_TOKENS", "length"},
		{"SAFETY", "content_filter"},
		{"RECITATION", "content_filter"},
		{"PROHIBITED_CONTENT", "content_filter"},
		{"SPII", "content_filter"},
		{"MODEL_ARMOR", "content_filter"},
		{"MALFORMED_FUNCTION_CALL", "stop"},
		{"OTHER", "stop"},
		{"", ""},
	}
	for _, c := range cases {
		if got := geminicliFinishReason(c.fr, false); got != c.want {
			t.Errorf("finishReason(%q) = %q, want %q", c.fr, got, c.want)
		}
	}
	// 有工具调用且 stop → tool_calls
	if got := geminicliFinishReason("STOP", true); got != "tool_calls" {
		t.Errorf("有工具时 STOP 应为 tool_calls，实际 %q", got)
	}
}

func TestGeminiUsage(t *testing.T) {
	meta := map[string]any{
		"promptTokenCount":        float64(10),
		"candidatesTokenCount":    float64(20),
		"totalTokenCount":         float64(30),
		"cachedContentTokenCount": float64(5),
		"thoughtsTokenCount":      float64(3),
	}
	u := GeminiUsage(meta)
	if firstInt(u, "prompt_tokens") != 10 || firstInt(u, "completion_tokens") != 20 || firstInt(u, "total_tokens") != 30 {
		t.Errorf("基础用量错误: %+v", u)
	}
	pd, _ := u["prompt_tokens_details"].(map[string]any)
	if firstInt(pd, "cached_tokens") != 5 {
		t.Errorf("cached_tokens 错误: %+v", pd)
	}
	cd, _ := u["completion_tokens_details"].(map[string]any)
	if firstInt(cd, "reasoning_tokens") != 3 {
		t.Errorf("reasoning_tokens 错误: %+v", cd)
	}
	if GeminiUsage(nil) != nil {
		t.Error("nil meta 应返回 nil")
	}
	// 缺 totalTokenCount 时用 prompt+out 补
	if got := GeminiUsage(map[string]any{"promptTokenCount": float64(4), "candidatesTokenCount": float64(6)}); firstInt(got, "total_tokens") != 10 {
		t.Errorf("缺 total 时应补算, got %+v", got)
	}
}

func TestGeminiDeltaFromResponse(t *testing.T) {
	st := NewGeminiStreamState("m")
	resp := map[string]any{
		"candidates": []any{map[string]any{
			"content": map[string]any{"parts": []any{
				map[string]any{"text": "正文"},
				map[string]any{"text": "思考", "thought": true},
				map[string]any{"functionCall": map[string]any{"name": "f1", "args": map[string]any{"a": 1}, "id": "c1"}},
			}},
			"finishReason": "STOP",
		}},
	}
	delta, finish, hasPart := GeminiDeltaFromResponse(resp, st)
	if !hasPart {
		t.Error("hasPart 应为 true")
	}
	if strOf(delta, "content") != "正文" {
		t.Errorf("content = %q", strOf(delta, "content"))
	}
	if strOf(delta, "reasoning_content") != "思考" {
		t.Errorf("reasoning_content = %q（thought=true 的 part 应进思考链）", strOf(delta, "reasoning_content"))
	}
	calls, _ := delta["tool_calls"].([]any)
	if len(calls) != 1 {
		t.Fatalf("tool_calls 数 = %d", len(calls))
	}
	tc, _ := calls[0].(map[string]any)
	if strOf(tc, "id") != "c1" || strOf(tc, "type") != "function" {
		t.Errorf("tool_call 形状错误: %+v", tc)
	}
	fn, _ := tc["function"].(map[string]any)
	// args 对象要序列化成 arguments 字符串（OpenAI 客户端按字符串解析）
	if !strings.Contains(strOf(fn, "arguments"), `"a":1`) {
		t.Errorf("arguments 应为 JSON 字符串: %q", strOf(fn, "arguments"))
	}
	// 有工具 → finish 应为 tool_calls
	if finish != "tool_calls" {
		t.Errorf("finish = %q, want tool_calls", finish)
	}
}

func TestGeminiThoughtSignatureCounts(t *testing.T) {
	// Gemini 3 会先回只带 thoughtSignature 的 part；必须记为「收到过内容」，
	// 否则整段流会被判空而丢弃。
	st := NewGeminiStreamState("m")
	resp := map[string]any{"candidates": []any{map[string]any{
		"content": map[string]any{"parts": []any{
			map[string]any{"thoughtSignature": "sig"},
		}},
	}}}
	_, _, hasPart := GeminiDeltaFromResponse(resp, st)
	if !hasPart {
		t.Error("只带 thoughtSignature 的 part 也应算有内容")
	}
}

func TestGeminiStreamConverter(t *testing.T) {
	conv := NewGeminiStreamConverter("gemini-2.5-flash")
	// 分块喂入，半帧要留到下一块
	chunks := []string{
		`data: {"response":{"candidates":[{"content":{"parts":[{"te`,
		"xt\":\"你好\"}]}}]}}\n\n",
		"data: {\"response\":{\"candidates\":[{\"content\":{\"parts\":[]},\"finishReason\":\"STOP\"}]," +
			"\"usageMetadata\":{\"promptTokenCount\":3,\"candidatesTokenCount\":5,\"totalTokenCount\":8}}}\n\n",
	}
	var out strings.Builder
	for _, c := range chunks {
		out.WriteString(conv.Feed(c))
	}
	got := out.String()
	if !strings.Contains(got, `"content":"你好"`) {
		t.Errorf("应输出正文增量: %q", got)
	}
	if !strings.Contains(got, "chat.completion.chunk") {
		t.Errorf("object 应为 chat.completion.chunk: %q", got)
	}
	if !strings.Contains(got, `"finish_reason":"stop"`) {
		t.Errorf("应输出 finish_reason: %q", got)
	}
	if conv.SSEError() != "" {
		t.Errorf("不应有错误: %s", conv.SSEError())
	}
	// Finish 收尾帧
	if fin := conv.Finish(); !strings.Contains(fin, "chat.completion.chunk") {
		t.Errorf("收尾帧形状错误: %q", fin)
	}
}

func TestGeminiStreamError(t *testing.T) {
	conv := NewGeminiStreamConverter("m")
	out := conv.Feed("data: {\"error\":{\"message\":\"quota\"}}\n\n")
	if out != "" {
		t.Errorf("错误帧不应输出内容: %q", out)
	}
	if !strings.Contains(conv.SSEError(), "quota") {
		t.Errorf("应记录上游错误: %q", conv.SSEError())
	}
}

func TestGeminiCompletionFromJSON(t *testing.T) {
	raw := `{"response":{"candidates":[{"content":{"parts":[{"text":"安"},{"text":"想一想","thought":true}]},"finishReason":"STOP"}],` +
		`"usageMetadata":{"promptTokenCount":49,"candidatesTokenCount":75,"totalTokenCount":124}}}`
	var got map[string]any
	if err := json.Unmarshal([]byte(GeminiCompletionFromJSON(raw, "gemini-2.5-flash")), &got); err != nil {
		t.Fatalf("不是合法 JSON: %v", err)
	}
	if strOf(got, "object") != "chat.completion" {
		t.Errorf("object = %q", strOf(got, "object"))
	}
	choices, _ := got["choices"].([]any)
	choice, _ := choices[0].(map[string]any)
	msg, _ := choice["message"].(map[string]any)
	if strOf(msg, "content") != "安" {
		t.Errorf("content = %q", strOf(msg, "content"))
	}
	if strOf(msg, "reasoning_content") != "想一想" {
		t.Errorf("reasoning_content = %q", strOf(msg, "reasoning_content"))
	}
	if strOf(choice, "finish_reason") != "stop" {
		t.Errorf("finish_reason = %q", strOf(choice, "finish_reason"))
	}
	if u, ok := got["usage"].(map[string]any); !ok || firstInt(u, "total_tokens") != 124 {
		t.Errorf("usage 错误: %+v", got["usage"])
	}
	// 无法识别的响应原样返回（错误体由上层收敛文案）
	if s := GeminiCompletionFromJSON(`{"error":{"message":"x"}}`, "m"); s != `{"error":{"message":"x"}}` {
		t.Errorf("错误体应原样返回, got %q", s)
	}
}

func TestGeminiParseCredential(t *testing.T) {
	// 官方 oauth_creds.json 形状
	c := GeminiParseCredential(`{"access_token":"at","refresh_token":"rt","expiry_date":1796000000000,` +
		`"scope":"s","token_type":"Bearer","project_id":"p1"}`)
	if c == nil || c.AccessToken != "at" || c.RefreshToken != "rt" || c.ProjectID != "p1" {
		t.Fatalf("解析失败: %+v", c)
	}
	if c.ExpiresAtMs != 1796000000000 {
		t.Errorf("expiry_date = %d", c.ExpiresAtMs)
	}
	// 两个 token 都缺 → nil
	if GeminiParseCredential(`{}`) != nil {
		t.Error("空凭据应为 nil")
	}
	if GeminiParseCredential("not json") != nil {
		t.Error("非 JSON 应为 nil")
	}
	// 序列化后能再解析回来（往返一致）
	s := GeminiSerializeCredential(c)
	c2 := GeminiParseCredential(s)
	if c2 == nil || c2.AccessToken != c.AccessToken || c2.ProjectID != c.ProjectID {
		t.Errorf("序列化往返失败: %s", s)
	}
}

func TestGeminiTokenPrefixMask(t *testing.T) {
	// 只留前 6 位
	if got := GeminiTokenPrefix("abcdefghij"); got != "abcdef…" {
		t.Errorf("TokenPrefix = %q", got)
	}
	if GeminiTokenPrefix("") != "" {
		t.Error("空 token 应为空串")
	}
	// 脱敏：文本里的敏感串被替换
	got := GeminiMask("error: refresh abcdefghij invalid", []string{"abcdefghij"})
	if strings.Contains(got, "abcdefghij") {
		t.Errorf("敏感串未脱敏: %q", got)
	}
}

func TestIFlowAppError(t *testing.T) {
	// 实测：无效 Key 时上游回 HTTP 200 + {"status":"434","msg":"Invalid apiKey..."}
	msg := IFlowAppError(`{"status":"434","msg":"Invalid apiKey"}`)
	if !strings.Contains(msg, "434") || !strings.Contains(msg, "Invalid apiKey") {
		t.Errorf("应识别为错误信封: %q", msg)
	}
	// 正常响应不能被误判
	for _, ok := range []string{
		`{"choices":[]}`,
		`{"data":[]}`,
		`{"choices":[{"message":{"content":"hi"}}],"status":"1"}`,
		`not json`,
		``,
	} {
		if got := IFlowAppError(ok); got != "" {
			t.Errorf("正常响 %q 被误判为错误: %q", ok, got)
		}
	}
}

func TestIFlowStreamError(t *testing.T) {
	if got := IFlowStreamError(`{"status":"434","msg":"bad"}`); !strings.Contains(got, "bad") {
		t.Errorf("流式错误识别失败: %q", got)
	}
	// 正常 SSE 帧不以 { 开头
	if got := IFlowStreamError("data: {\"choices\":[]}"); got != "" {
		t.Errorf("SSE 帧不应判错: %q", got)
	}
}

func TestIFlowParseCredential(t *testing.T) {
	// 裸 Key
	c := IFlowParseCredential("sk-abcdefgh")
	if c == nil || c.APIKey != "sk-abcdefgh" {
		t.Fatalf("裸 Key 解析失败: %+v", c)
	}
	// JSON 形状
	c = IFlowParseCredential(`{"apiKey":"sk-xyz12345","expiresAtMs":1796000000000}`)
	if c == nil || c.APIKey != "sk-xyz12345" || c.ExpiresAtMs != 1796000000000 {
		t.Fatalf("JSON 解析失败: %+v", c)
	}
	// 非法：太短 / 含空白 / 含 CRLF（防请求头注入）
	for _, bad := range []string{"", "short", "sk-abc defgh", "sk-abc\r\ndefgh", "sk-abc\ndefgh"} {
		if IFlowParseCredential(bad) != nil {
			t.Errorf("%q 应解析失败", bad)
		}
	}
}

func TestIFlowMaskKey(t *testing.T) {
	if got := IFlowMaskKey("sk-abcdefghij"); !strings.HasPrefix(got, "sk-a") || strings.Contains(got, "defghij") {
		t.Errorf("脱敏失败: %q", got)
	}
	if IFlowMaskKey("") != "(空)" {
		t.Error("空 Key 文案错误")
	}
	if !strings.Contains(IFlowMaskKey("abc"), "长度 3") {
		t.Error("短 Key 应给出长度")
	}
}

func TestQwenParseCredential(t *testing.T) {
	// 裸 token（形状合规才能接受，避免把任意文本当 token 发给上游）
	c := QwenParseCredential("abcdefghij1234567890")
	if c == nil || c.AccessToken != "abcdefghij1234567890" {
		t.Fatalf("裸 token 解析失败: %+v", c)
	}
	// JSON 形状
	c = QwenParseCredential(`{"accessToken":"at","refreshToken":"rt","expiresAtMs":1796000000000,"resourceUrl":"r.example.com"}`)
	if c == nil || c.AccessToken != "at" || c.RefreshToken != "rt" || c.ResourceURL != "r.example.com" {
		t.Fatalf("JSON 解析失败: %+v", c)
	}
	// 非法
	for _, bad := range []string{"", "short", "has space in it here"} {
		if QwenParseCredential(bad) != nil {
			t.Errorf("%q 应解析失败", bad)
		}
	}
}

func TestQwenEndpoint(t *testing.T) {
	// 后台配置的 base_url 优先
	if got := qwenEndpoint(map[string]any{"base_url": "https://x/chat"}, &QwenCredential{}); got != "https://x/chat" {
		t.Errorf("base_url 优先失败: %q", got)
	}
	// 未配置 base_url 时用 resourceUrl + /v1
	got := qwenEndpoint(map[string]any{}, &QwenCredential{ResourceURL: "https://r.example.com"})
	if got != "https://r.example.com/v1/chat/completions" {
		t.Errorf("resourceUrl 拼接错误: %q", got)
	}
	// resourceUrl 已含 /v1 不重复拼
	got = qwenEndpoint(map[string]any{}, &QwenCredential{ResourceURL: "https://r.example.com/v1"})
	if got != "https://r.example.com/v1/chat/completions" {
		t.Errorf("/v1 重复拼接: %q", got)
	}
	// 都没有 → 缺省 dashscope
	if got := qwenEndpoint(map[string]any{}, &QwenCredential{}); got != QwenDefaultChatURL() {
		t.Errorf("缺省地址错误: %q", got)
	}
}

func TestQwenUpstreamHeaders(t *testing.T) {
	c := &QwenCredential{AccessToken: "at"}
	headers := qwenUpstreamHeaders(c, true)
	got := map[string]string{}
	for _, h := range headers {
		got[h.Name] = h.Value
	}
	if got["Authorization"] != "Bearer at" {
		t.Errorf("Authorization = %q", got["Authorization"])
	}
	if got["Accept"] != "text/event-stream" {
		t.Errorf("流式 Accept = %q", got["Accept"])
	}
	// 官方 CLI 身份头（缺了更容易被限流/风控）
	if got["X-DashScope-AuthType"] != "qwen-oauth" {
		t.Errorf("X-DashScope-AuthType = %q", got["X-DashScope-AuthType"])
	}
	if !strings.HasPrefix(got["User-Agent"], "QwenCode/") {
		t.Errorf("User-Agent = %q", got["User-Agent"])
	}
	if got["X-DashScope-UserAgent"] != got["User-Agent"] {
		t.Error("X-DashScope-UserAgent 应与 User-Agent 一致")
	}
}

func TestQwenCatalogModels(t *testing.T) {
	models := QwenCatalogModels()
	if len(models) != 4 {
		t.Errorf("模型数 = %d, want 4", len(models))
	}
	ids := make([]string, 0, len(models))
	for _, m := range models {
		ids = append(ids, strOf(m, "id"))
	}
	want := []string{"coder-model", "vision-model", "qwen3-coder-plus", "qwen3-coder-flash"}
	if !reflect.DeepEqual(ids, want) {
		t.Errorf("模型顺序/内容不一致\n got=%v\nwant=%v", ids, want)
	}
}

func TestGeminiCatalogModels(t *testing.T) {
	models := GeminiCatalogModels()
	if len(models) != 11 {
		t.Errorf("模型数 = %d, want 11", len(models))
	}
	// 首项是参考实现的缺省模型
	if strOf(models[0], "id") != "gemini-3-flash-preview" {
		t.Errorf("首项 = %q", strOf(models[0], "id"))
	}
	// 全部多模态
	for _, m := range models {
		if b, _ := m["vision"].(bool); !b {
			t.Errorf("%s 应标记 vision", strOf(m, "id"))
		}
	}
}

func TestIFlowCatalogModels(t *testing.T) {
	models := IFlowCatalogModels()
	if len(models) != 6 {
		t.Errorf("模型数 = %d, want 6", len(models))
	}
	// 只有 qwen3-vl-plus 有视觉
	for _, m := range models {
		wantVision := m.ID == "qwen3-vl-plus"
		if m.Vision != wantVision {
			t.Errorf("%s vision = %v, want %v", m.ID, m.Vision, wantVision)
		}
	}
}

func TestIFlowBuildRequest(t *testing.T) {
	// 缺 Key 必须报错（不能发空 Bearer）
	if _, err := IFlowBuildRequest(map[string]any{}, nil, map[string]any{"model": "m"}, false); err == nil {
		t.Error("缺凭据应报错")
	}
	// 缺模型名必须报错
	if _, err := IFlowBuildRequest(map[string]any{}, &IFlowCredential{APIKey: "sk-abcdefgh"},
		map[string]any{}, false); err == nil {
		t.Error("缺模型名应报错")
	}
	up, err := IFlowBuildRequest(
		map[string]any{"base_url": "https://apis.iflow.cn/v1/chat/completions"},
		&IFlowCredential{APIKey: "sk-abcdefgh"},
		map[string]any{"model": "glm-4.6", "stream": false}, true)
	if err != nil {
		t.Fatalf("构造失败: %v", err)
	}
	if up.URL != "https://apis.iflow.cn/v1/chat/completions" {
		t.Errorf("URL = %q", up.URL)
	}
	// 请求体透传：stream 按调用方语义改写，其余字段保留
	var body map[string]any
	if err := json.Unmarshal(up.Payload, &body); err != nil {
		t.Fatalf("payload 不是合法 JSON: %v", err)
	}
	if body["stream"] != true {
		t.Errorf("stream = %v, want true", body["stream"])
	}
	if strOf(body, "model") != "glm-4.6" {
		t.Errorf("model 丢失: %v", body["model"])
	}
}


// normalizeJSON 把任意值经 JSON 往返归一（统一数字类型为 float64、
// 消除 Go map 键序与 PHP 插入序的差异），用于语义比较。
func normalizeJSON(v any) any {
	b, err := json.Marshal(v)
	if err != nil {
		return nil
	}
	var out any
	if json.Unmarshal(b, &out) != nil {
		return nil
	}
	return out
}

func TestQwenVerifierKeyFitsSettingsColumn(t *testing.T) {
	// settings.skey 是 varchar(64)：键过长会被 MySQL 截断/报错，verifier 就存不进去，
	// 轮询必然报「设备码已过期」——这是踩过的真实 bug（sha256 时键长 73）。
	key := qwenVerifierKey("some-device-code-value")
	if len(key) > 64 {
		t.Errorf("qwenVerifierKey 长度 %d 超过 settings.skey 的 varchar(64)", len(key))
	}
	// 必须是 49（qwen_dev_ 9 + sha1 40），与 PHP 完全一致才能跨版本复用未过期的 verifier
	if len(key) != 49 {
		t.Errorf("qwenVerifierKey 长度 = %d，want 49（与 PHP sha1 一致）", len(key))
	}
	if !strings.HasPrefix(key, "qwen_dev_") {
		t.Errorf("键前缀错误: %q", key)
	}
	// 同一 device_code 必须得到同一键（轮询靠它找回 verifier）
	if qwenVerifierKey("abc") != qwenVerifierKey("abc") {
		t.Error("同一 device_code 应得到同一键")
	}
	if qwenVerifierKey("abc") == qwenVerifierKey("abd") {
		t.Error("不同 device_code 应得到不同键")
	}
}
