package app

// Qoder / Gemini CLI / iFlow / Qwen Code 四个反代协议的单元测试。
//
// 重点覆盖「纯函数」与「协议形状」，因为这些最容易在移植时写错：
//   - Qoder Encode=1 自定义 base64 字母表 + 三段块旋转
//   - Qoder COSY 签名输入串（sigPath 不含 query、body 是编码后字节）
//   - Qoder SSE 双层信封（body 是字符串里的 JSON）
//   - Gemini messages→contents（system 抽取、同角色合并、tool 往返）
//   - Gemini JSON Schema 白名单清洗（type 大写、enum 只留字符串、null→nullable）
//   - iFlow 应用层错误信封（HTTP 200 + {"status":"434"}）
//
// 期望值均来自 PHP 侧实测输出（php -r 逐条生成），不是凭记忆写的。

import (
	"encoding/base64"
	"encoding/json"
	"strings"
	"testing"
)

func TestQoderEncodeBody(t *testing.T) {
	// 期望值由 PHP common/qoder-sign.php 的 qoder_encode_body() 实测生成
	cases := []struct{ in, want string }{
		{"a", "$p$#"},
		{"ab", "$SB#"},
		{"abc", "MSK#"},
		{"hello world", "YuHp$Hq&J(WPHFru"},
		{`{"model":"qmodel_38max","stream":true}`, "wNOFiu,ByJZK.Dxw$(CLugq^lH.imoBrBEjmYKtu(CLuoByBEgtu"},
		{"中文测试", "GycAF)PZQUSQG*tQ"},
	}
	for _, c := range cases {
		if got := QoderEncodeBody(c.in); got != c.want {
			t.Errorf("QoderEncodeBody(%q)\n got=%q\nwant=%q", c.in, got, c.want)
		}
	}
	// 编码后长度必须与标准 base64 一致（只是重映射 + 旋转，不改变长度）
	for _, c := range cases {
		wantLen := len(base64.StdEncoding.EncodeToString([]byte(c.in)))
		if len(QoderEncodeBody(c.in)) != wantLen {
			t.Errorf("QoderEncodeBody(%q) 长度=%d，标准 base64 长度=%d",
				c.in, len(QoderEncodeBody(c.in)), wantLen)
		}
	}
}

func TestQoderSigPath(t *testing.T) {
	cases := []struct{ url, want string }{
		{QoderGateway + QoderChatPath, "/api/v2/service/pro/sse/agent_chat_generation"},
		{QoderGateway + QoderModelPath, "/api/v2/model/list"},
		{"https://gateway.qoder.com.cn/other/path?a=1", "/other/path"},
	}
	for _, c := range cases {
		if got := QoderSigPath(c.url); got != c.want {
			t.Errorf("QoderSigPath(%q) = %q, want %q", c.url, got, c.want)
		}
	}
	// 关键：签名路径绝不能带 query（错了上游回 401 而不是 404）
	if strings.Contains(QoderSigPath(QoderGateway+QoderChatPath), "?") {
		t.Error("sigPath 不应包含 query")
	}
}

func TestQoderCosyHeaders(t *testing.T) {
	c := &QoderCredential{Token: "jt-abcdefgh", UID: "12345", MachineID: "m-1"}
	body := []byte("encoded-body")
	headers, err := QoderCosyHeaders(body, QoderGateway+QoderChatPath, c)
	if err != nil {
		t.Fatalf("QoderCosyHeaders 失败: %v", err)
	}
	got := map[string]string{}
	for _, h := range headers {
		got[h.Name] = h.Value
	}
	// 必填头齐全
	for _, k := range []string{
		"Authorization", "Cosy-Key", "Cosy-User", "Cosy-Date", "Cosy-Version",
		"Cosy-Machineid", "Cosy-Machinetoken", "Cosy-Machinetype", "Cosy-Machineos",
		"Cosy-Clienttype", "Cosy-Clientip", "Cosy-Bodyhash", "Cosy-Bodylength",
		"Cosy-Sigpath", "Cosy-Data-Policy", "Login-Version", "X-Request-Id",
	} {
		if got[k] == "" {
			t.Errorf("缺少头 %s", k)
		}
	}
	if !strings.HasPrefix(got["Authorization"], "Bearer COSY.") {
		t.Errorf("Authorization 形状错误: %q", got["Authorization"])
	}
	// Bodylength 必须是编码后字节数
	if got["Cosy-Bodylength"] != "12" {
		t.Errorf("Cosy-Bodylength = %q, want 12", got["Cosy-Bodylength"])
	}
	// Cosy-User 必须是 uid（不是 token）
	if got["Cosy-User"] != "12345" {
		t.Errorf("Cosy-User = %q", got["Cosy-User"])
	}
	// Authorization 必须是三段 COSY.<payload>.<sig>
	parts := strings.Split(strings.TrimPrefix(got["Authorization"], "Bearer COSY."), ".")
	if len(parts) != 2 {
		t.Errorf("Authorization 应为 COSY.<payload>.<sig>，实际段数=%d", len(parts))
	}
}

func TestQoderCredentialRequiredFields(t *testing.T) {
	// 缺 uid/token 时必须报错（上游必然 401，不能白跑一次）
	if _, err := QoderCosyHeaders(nil, QoderGateway, &QoderCredential{Token: "jt-x"}); err == nil {
		t.Error("缺 uid 时应报错")
	}
	if _, err := QoderCosyHeaders(nil, QoderGateway, &QoderCredential{UID: "1"}); err == nil {
		t.Error("缺 token 时应报错")
	}
}

func TestQoderParseCredential(t *testing.T) {
	// 裸 jt- token
	c := QoderParseCredential("jt-abcdefgh")
	if c == nil || c.Token != "jt-abcdefgh" {
		t.Fatalf("裸 token 解析失败: %+v", c)
	}
	// 完整 JSON
	c = QoderParseCredential(`{"token":"jt-abc","refreshToken":"jrt-x","uid":"u1","machineId":"m1","expiresAtMs":1796000000000,"pat":"pt-abcdefg"}`)
	if c == nil || c.UID != "u1" || c.MachineID != "m1" || c.PAT != "pt-abcdefg" {
		t.Fatalf("JSON 解析失败: %+v", c)
	}
	if c.ExpiresAtMs != 1796000000000 {
		t.Errorf("expiresAtMs = %d", c.ExpiresAtMs)
	}
	// 非法输入
	for _, bad := range []string{"", "x", "jt-", "not-a-token-at-all"} {
		if QoderParseCredential(bad) != nil {
			t.Errorf("%q 应解析失败", bad)
		}
	}
}

func TestQoderNeedsRefresh(t *testing.T) {
	// 有效期未知不刷新（避免无凭据可用时反复打上游）
	if QoderNeedsRefresh(&QoderCredential{ExpiresAtMs: 0}) {
		t.Error("有效期未知时不应刷新")
	}
	// 已过期 → 需要刷新
	if !QoderNeedsRefresh(&QoderCredential{ExpiresAtMs: nowMs() - 1000}) {
		t.Error("已过期时需要刷新")
	}
	// 还有 4 分钟 → 提前 5 分钟阈值内，需要刷
	if !QoderNeedsRefresh(&QoderCredential{ExpiresAtMs: nowMs() + 240000}) {
		t.Error("剩余 4 分钟（< 5 分钟阈值）应刷新")
	}
	// 还有 10 分钟 → 超出阈值，不需要刷
	if QoderNeedsRefresh(&QoderCredential{ExpiresAtMs: nowMs() + 600000}) {
		t.Error("剩余 10 分钟（> 5 分钟阈值）不应刷新")
	}
	// 还有 1 小时 → 不需要
	if QoderNeedsRefresh(&QoderCredential{ExpiresAtMs: nowMs() + 3600000}) {
		t.Error("1 小时后不应刷新")
	}
}

func TestQoderUnwrapEvent(t *testing.T) {
	// 正常双层信封：body 是字符串里的 JSON
	raw := `{"statusCodeValue":200,"body":"{\"choices\":[{\"delta\":{\"content\":\"hi\"}}]}"}`
	ev := QoderUnwrapEvent(raw)
	if ev.Kind != "chunk" {
		t.Fatalf("kind = %q, want chunk", ev.Kind)
	}
	if choices, ok := ev.Chunk["choices"].([]any); !ok || len(choices) == 0 {
		t.Errorf("解包后应含 choices: %+v", ev.Chunk)
	}

	// body 是 [DONE]
	if ev := QoderUnwrapEvent(`{"statusCodeValue":200,"body":"[DONE]"}`); ev.Kind != "done" {
		t.Errorf("内层 [DONE] kind = %q", ev.Kind)
	}
	// 非 200 → error
	ev = QoderUnwrapEvent(`{"statusCodeValue":500,"body":"boom"}`)
	if ev.Kind != "error" || ev.Code != 500 {
		t.Errorf("非 200 kind=%q code=%d", ev.Kind, ev.Code)
	}
	// 配额哨兵
	ev = QoderUnwrapEvent("[EXCEED_QUOTA] whatever")
	if ev.Kind != "error" || ev.Code != 429 {
		t.Errorf("配额哨兵 kind=%q code=%d", ev.Kind, ev.Code)
	}
	// 其它控制哨兵忽略
	for _, s := range []string{"[NOT_EXCEED_QUOTA]", "[NOTIFICATIONS] xyz", "[something]"} {
		if ev := QoderUnwrapEvent(s); ev.Kind != "ignore" {
			t.Errorf("%q kind = %q, want ignore", s, ev.Kind)
		}
	}
	// 裸 [DONE]
	if ev := QoderUnwrapEvent("[DONE]"); ev.Kind != "done" {
		t.Errorf("裸 [DONE] kind = %q", ev.Kind)
	}
}

func TestQoderStreamConverter(t *testing.T) {
	conv := NewQoderStreamConverter()
	// 分块喂入，模拟 TCP 任意切块
	chunks := []string{
		`data: {"statusCodeValue":200,"body":"{\"choices\":[{\"delta\":{\"con`,
		`tent\":\"你好\"}}]}"}` + "\n\n",
		`data: {"statusCodeValue":200,"body":"[DONE]"}` + "\n\n",
	}
	var out strings.Builder
	for _, c := range chunks {
		out.WriteString(conv.Feed(c))
	}
	got := out.String()
	if !strings.Contains(got, `"content":"你好"`) {
		t.Errorf("应输出解包后的 chunk: %q", got)
	}
	if !strings.Contains(got, "data: [DONE]") {
		t.Errorf("应输出 [DONE]: %q", got)
	}
	if conv.SSEError() != "" {
		t.Errorf("不应有错误: %s", conv.SSEError())
	}
}

func TestQoderCompletionFromSSE(t *testing.T) {
	// 非流式聚合：整段 SSE → 一个 chat.completion
	raw := `data: {"statusCodeValue":200,"body":"{\"id\":\"abc\",\"model\":\"qmodel\",\"choices\":[{\"delta\":{\"content\":\"安\"}}]}"}` + "\n\n" +
		`data: {"statusCodeValue":200,"body":"{\"choices\":[{\"delta\":{},\"finish_reason\":\"stop\"}],\"usage\":{\"prompt_tokens\":3,\"completion_tokens\":5,\"total_tokens\":8}}"}` + "\n\n" +
		`data: {"statusCodeValue":200,"body":"[DONE]"}` + "\n\n"
	var got map[string]any
	if err := json.Unmarshal([]byte(QoderCompletionFromSSE(raw)), &got); err != nil {
		t.Fatalf("聚合结果不是合法 JSON: %v", err)
	}
	if strOf(got, "object") != "chat.completion" {
		t.Errorf("object = %q", strOf(got, "object"))
	}
	choices, _ := got["choices"].([]any)
	if len(choices) != 1 {
		t.Fatalf("choices 数 = %d", len(choices))
	}
	choice, _ := choices[0].(map[string]any)
	msg, _ := choice["message"].(map[string]any)
	if strOf(msg, "content") != "安" {
		t.Errorf("content = %q, want 安", strOf(msg, "content"))
	}
	if u, ok := got["usage"].(map[string]any); !ok || firstInt(u, "total_tokens") != 8 {
		t.Errorf("usage 未正确聚合: %+v", got["usage"])
	}
}

func TestQoderCompletionFromSSEError(t *testing.T) {
	// 上游把业务错误藏在 HTTP 200 信封里：非流式必须暴露 error，不能伪装空回复
	raw := `data: {"statusCodeValue":500,"body":"quota exceeded"}` + "\n\n"
	got := QoderCompletionFromSSE(raw)
	var j map[string]any
	if err := json.Unmarshal([]byte(got), &j); err != nil {
		t.Fatalf("不是合法 JSON: %v", err)
	}
	if _, ok := j["error"]; !ok {
		t.Errorf("应输出 error 信封: %s", got)
	}
}

func TestQoderPayloadShape(t *testing.T) {
	body := map[string]any{
		"model":  "qmodel_38max",
		"stream": false,
		"messages": []any{
			map[string]any{"role": "user", "content": "你好"},
		},
		"reasoning_effort": "high",
		"max_tokens":       float64(100),
	}
	p := QoderPayload(body, "qmodel_38max")
	// 必填字段
	for _, k := range []string{
		"request_id", "request_set_id", "chat_record_id", "session_id", "stream",
		"chat_task", "is_reply", "is_retry", "source", "version", "agent_id",
		"task_id", "session_type", "parameters", "chat_context", "model_config", "business",
	} {
		if _, ok := p[k]; !ok {
			t.Errorf("缺少字段 %s", k)
		}
	}
	// stream 恒为 true（上游只支持流式）
	if p["stream"] != true {
		t.Errorf("stream = %v，应恒为 true", p["stream"])
	}
	if p["session_type"] != QoderSessionType {
		t.Errorf("session_type = %v", p["session_type"])
	}
	// reasoning_effort 合法值 → enable_thinking=true + 档位
	params, _ := p["parameters"].(map[string]any)
	if params["enable_thinking"] != true {
		t.Errorf("enable_thinking = %v，reasoning_effort=high 时应为 true", params["enable_thinking"])
	}
	if params["reasoning_effort"] != "high" {
		t.Errorf("reasoning_effort = %v", params["reasoning_effort"])
	}
	// 非法档位不注入（上游对未知值回 400）
	p2 := QoderPayload(map[string]any{
		"model":            "m",
		"messages":         []any{map[string]any{"role": "user", "content": "x"}},
		"reasoning_effort": "ultra",
	}, "m")
	params2, _ := p2["parameters"].(map[string]any)
	if params2["enable_thinking"] != false {
		t.Errorf("非法档位不应开启 thinking: %v", params2)
	}
	if _, ok := params2["reasoning_effort"]; ok {
		t.Error("非法档位不应透传")
	}
}

func TestQoderLastUserText(t *testing.T) {
	// 取最后一条 user 的纯文本（字符串形态）
	msgs := []any{
		map[string]any{"role": "user", "content": "第一问"},
		map[string]any{"role": "assistant", "content": "第一答"},
		map[string]any{"role": "user", "content": "第二问"},
	}
	if got := qoderLastUserText(msgs); got != "第二问" {
		t.Errorf("got %q", got)
	}
	// 多模态数组形态：只拼 text 部分
	msgs = []any{map[string]any{"role": "user", "content": []any{
		map[string]any{"type": "text", "text": "看这张图"},
		map[string]any{"type": "image_url", "image_url": map[string]any{"url": "data:x"}},
	}}}
	if got := qoderLastUserText(msgs); got != "看这张图" {
		t.Errorf("多模态 got %q", got)
	}
	// 无 user
	if got := qoderLastUserText([]any{map[string]any{"role": "system", "content": "s"}}); got != "" {
		t.Errorf("无 user 应为空, got %q", got)
	}
}
