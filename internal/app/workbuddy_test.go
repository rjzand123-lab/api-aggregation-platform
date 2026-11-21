package app

import (
	"encoding/json"
	"strings"
	"testing"
)

// TestWorkBuddyPrepareBody 请求体改写
func TestWorkBuddyPrepareBody(t *testing.T) {
	a := testApp(t)

	// 国区：developer→system、抹指纹、强制 stream
	body := map[string]any{
		"model": "hy4free",
		"messages": []any{
			map[string]any{"role": "developer", "content": "You are DeepSeek Harness agent"},
			map[string]any{"role": "user", "content": "hi"},
		},
	}
	out := a.WorkBuddyPrepareBody(body, "www.codebuddy.cn")
	if out["stream"] != true {
		t.Error("必须强制 stream=true")
	}
	msgs := out["messages"].([]any)
	first := msgs[0].(map[string]any)
	if first["role"] != "system" {
		t.Errorf("developer 必须改写为 system，实际 %v", first["role"])
	}
	content := first["content"].(string)
	if strings.Contains(strings.ToLower(content), "deepseek harness") {
		t.Errorf("DeepSeek Harness 指纹未抹除: %s", content)
	}
	t.Logf("国区首条: role=%v content=%q", first["role"], content)

	// 国区首条不是 system 时也要前置（与插件 ensureSystemHead 一致）
	body2 := map[string]any{
		"model": "hy4free",
		"messages": []any{
			map[string]any{"role": "user", "content": "hello"},
		},
	}
	out2 := a.WorkBuddyPrepareBody(body2, "www.codebuddy.cn")
	msgs2 := out2["messages"].([]any)
	if len(msgs2) != 2 {
		t.Fatalf("国区也应前置一条 system，实际 %d 条", len(msgs2))
	}
	f2 := msgs2[0].(map[string]any)
	if f2["role"] != "system" {
		t.Errorf("首条必须是 system，实际 %v", f2["role"])
	}
	if f2["content"] != "You are a helpful assistant." {
		t.Errorf("前置内容不对: %v", f2["content"])
	}
	t.Logf("国区首条（补后）: %+v", f2)
}

// TestWorkBuddyStripFingerprint 指纹两步法：整句替换 + 兜底词组抹除
func TestWorkBuddyStripFingerprint(t *testing.T) {
	cases := map[string]string{
		// 整句形态：替换成完整一句，不留残句
		"You are an AI agent powered by the DeepSeek Harness.": "You are an AI coding agent.",
		"You are an AI agent powered by DeepSeek Harness":      "You are an AI coding agent.",
		// 别的句式：兜底抹掉 vendor 词组
		"参考 deepseek-harness 的文档": "参考 the coding assistant 的文档",
		"nothing to strip here":   "",
	}
	for in, want := range cases {
		got := workbuddyStripFingerprint(in)
		if want == "" {
			if got != in {
				t.Errorf("无指纹文本不应被改: %q -> %q", in, got)
			}
			continue
		}
		if got != want {
			t.Errorf("strip(%q) = %q, want %q", in, got, want)
		}
		if strings.Contains(strings.ToLower(got), "harness") {
			t.Errorf("残留 harness: %q", got)
		}
	}
}

// TestWorkBuddyNormalizeToolChoice tool_choice 收敛到上游认识的字符串形态
func TestWorkBuddyNormalizeToolChoice(t *testing.T) {
	a := testApp(t)

	// 对象 function → 函数名字符串
	out := a.WorkBuddyPrepareBody(map[string]any{
		"tool_choice": map[string]any{"type": "function", "function": map[string]any{"name": "get_weather"}},
		"messages":    []any{map[string]any{"role": "user", "content": "x"}},
	}, "")
	if out["tool_choice"] != "get_weather" {
		t.Errorf("function 对象应退化成函数名，实际 %v", out["tool_choice"])
	}

	// 对象 auto / required → 字符串
	for _, typ := range []string{"auto", "required"} {
		o := a.WorkBuddyPrepareBody(map[string]any{
			"tool_choice": map[string]any{"type": typ},
			"messages":    []any{map[string]any{"role": "user", "content": "x"}},
		}, "")
		if o["tool_choice"] != typ {
			t.Errorf("%s 应退化成字符串，实际 %v", typ, o["tool_choice"])
		}
	}

	// "none" → 删 tool_choice 且连 tools/functions 一起删
	for _, none := range []any{"none", map[string]any{"type": "none"}} {
		o := a.WorkBuddyPrepareBody(map[string]any{
			"tool_choice": none,
			"tools":       []any{map[string]any{"type": "function"}},
			"functions":   []any{map[string]any{"name": "f"}},
			"messages":    []any{map[string]any{"role": "user", "content": "x"}},
		}, "")
		if _, ok := o["tool_choice"]; ok {
			t.Errorf("none 应删除 tool_choice，实际 %v", o["tool_choice"])
		}
		if _, ok := o["tools"]; ok {
			t.Error("none 应删除 tools")
		}
		if _, ok := o["functions"]; ok {
			t.Error("none 应删除 functions")
		}
	}

	// 普通字符串原样保留
	o := a.WorkBuddyPrepareBody(map[string]any{
		"tool_choice": "auto",
		"messages":    []any{map[string]any{"role": "user", "content": "x"}},
	}, "")
	if o["tool_choice"] != "auto" {
		t.Errorf("字符串 tool_choice 应原样保留，实际 %v", o["tool_choice"])
	}
}

// TestWorkBuddyMultiPartFingerprint 多模态 parts 里的指纹也要抹
func TestWorkBuddyMultiPartFingerprint(t *testing.T) {
	a := testApp(t)
	out := a.WorkBuddyPrepareBody(map[string]any{
		"messages": []any{map[string]any{
			"role": "user",
			"content": []any{
				map[string]any{"type": "text", "text": "You are an AI agent powered by the DeepSeek Harness."},
				map[string]any{"type": "image_url", "image_url": map[string]any{"url": "data:image/png;base64,AA"}},
			},
		}},
	}, "")
	msgs := out["messages"].([]any)
	// 第 0 条是我们补的 system，第 1 条才是原本的 user
	user := msgs[1].(map[string]any)
	parts := user["content"].([]any)
	text := parts[0].(map[string]any)["text"].(string)
	if strings.Contains(strings.ToLower(text), "harness") {
		t.Errorf("多模态 parts 里的指纹未抹除: %s", text)
	}
	// 图片 part 必须原样保留
	if parts[1].(map[string]any)["type"] != "image_url" {
		t.Error("非文本 part 不应被改动")
	}
}

// TestWorkBuddyRegion 区域判定
func TestWorkBuddyRegion(t *testing.T) {
	cases := map[string]string{
		"www.workbuddy.ai": "global",
		"workbuddy.ai":     "global",
		"www.codebuddy.cn": "cn",
		"":                 "cn",
	}
	for d, want := range cases {
		if got := WorkBuddyRegion(d); got != want {
			t.Errorf("region(%q) = %q, want %q", d, got, want)
		}
	}
	if WorkBuddyChatBase("www.workbuddy.ai") != "https://www.workbuddy.ai" {
		t.Error("国际版基址错误")
	}
	if WorkBuddyChatBase("www.codebuddy.cn") != "https://copilot.tencent.com" {
		t.Error("国区基址错误")
	}
}

// TestWorkBuddyHeaders 身份头完整性
func TestWorkBuddyHeaders(t *testing.T) {
	a := testApp(t)
	cred := &WorkBuddyCred{
		AccessToken: "tok123", UID: "u1", Domain: "www.codebuddy.cn",
	}
	hs := a.WorkBuddyHeaders(cred, "tok123")
	m := map[string]string{}
	for _, h := range hs {
		m[h.Name] = h.Value
	}
	// 必备身份头
	for _, k := range []string{
		"Authorization", "X-Product", "X-IDE-Type", "X-IDE-Name",
		"X-Private-Data", "x-codebuddy-request", "X-Agent-Intent",
		"X-Agent-Purpose", "X-User-Id", "X-IDE-Version", "Accept-Language",
	} {
		if m[k] == "" {
			t.Errorf("缺少必备头 %s", k)
		}
	}
	if m["Authorization"] != "Bearer tok123" {
		t.Errorf("Authorization 错误: %s", m["Authorization"])
	}
	// 归属头三者必须同值（此前 X-Product 是 SaaS，与 X-IDE-* 自相矛盾）
	if m["X-Product"] != m["X-IDE-Type"] || m["X-Product"] != m["X-IDE-Name"] {
		t.Errorf("归属头必须同值: Product=%q Type=%q Name=%q",
			m["X-Product"], m["X-IDE-Type"], m["X-IDE-Name"])
	}
	// 国区语言头是 zh-CN
	if m["Accept-Language"] != "zh-CN" {
		t.Errorf("国区 Accept-Language 应为 zh-CN，实际 %q", m["Accept-Language"])
	}
	// 缺 enterprise 时发 X-No-Enterprise-Id
	if m["X-No-Enterprise-Id"] != "1" {
		t.Error("缺 enterpriseId 时应发 X-No-Enterprise-Id: 1")
	}
	// 会话头两侧都发（国区缺了不被拒，但"只在一侧发"是历史缺陷只在国际版暴露的成因）
	for _, k := range []string{"X-Conversation-ID", "X-Conversation-Request-ID",
		"X-Conversation-Message-ID", "X-Root-Request-ID"} {
		if m[k] == "" {
			t.Errorf("国区也应发会话头 %s", k)
		}
		if len(m[k]) != 32 {
			t.Errorf("%s 应是 32 位十六进制 UUIDv7，实际 %q（长度 %d）", k, m[k], len(m[k]))
		}
	}
	t.Logf("国区头数=%d", len(hs))

	// 国际版：语言头 en-US，会话头同样齐全
	credG := &WorkBuddyCred{AccessToken: "t", UID: "u", Domain: "www.workbuddy.ai"}
	hsG := a.WorkBuddyHeaders(credG, "t")
	mg := map[string]string{}
	for _, h := range hsG {
		mg[h.Name] = h.Value
	}
	for _, k := range []string{"X-Conversation-ID", "X-Conversation-Request-ID",
		"X-Conversation-Message-ID", "X-Root-Request-ID"} {
		if mg[k] == "" {
			t.Errorf("国际版缺少会话头 %s", k)
		}
	}
	if mg["Accept-Language"] != "en-US" {
		t.Errorf("国际版 Accept-Language 应为 en-US，实际 %q", mg["Accept-Language"])
	}
	t.Logf("国际版头数=%d", len(hsG))
}

// TestWorkBuddyBillingBase 计费基址与 chat 基址必须不同（国区尤其）
func TestWorkBuddyBillingBase(t *testing.T) {
	if got := workbuddyBillingBase("www.workbuddy.ai"); got != "https://www.workbuddy.ai" {
		t.Errorf("国际版计费基址错误: %s", got)
	}
	// 国区计费走 codebuddy.cn，不是 chat 的 copilot.tencent.com
	if got := workbuddyBillingBase("www.codebuddy.cn"); got != "https://www.codebuddy.cn" {
		t.Errorf("国区计费基址错误: %s（应为 https://www.codebuddy.cn）", got)
	}
	// 与 chat 基址确实不同
	if workbuddyBillingBase("www.codebuddy.cn") == WorkBuddyChatBase("www.codebuddy.cn") {
		t.Error("国区计费基址不应与 chat 基址相同")
	}
}

// TestWorkBuddyBillingHeaders 计费头：带 X-Tenant-Id、不带 X-Agent-*
func TestWorkBuddyBillingHeaders(t *testing.T) {
	a := testApp(t)
	cred := &WorkBuddyCred{AccessToken: "tok", UID: "u1", Domain: "www.codebuddy.cn", EnterpriseID: "ent1"}
	hs := a.workbuddyBillingHeaders(cred)
	m := map[string]string{}
	for _, h := range hs {
		m[h.Name] = h.Value
	}
	// 企业号：两个 ID 头成对发
	if m["X-Enterprise-Id"] != "ent1" || m["X-Tenant-Id"] != "ent1" {
		t.Errorf("企业号应同时发 X-Enterprise-Id 与 X-Tenant-Id，实际 %q / %q",
			m["X-Enterprise-Id"], m["X-Tenant-Id"])
	}
	// 计费不是对话，不应带 X-Agent-*
	if m["X-Agent-Intent"] != "" || m["X-Agent-Purpose"] != "" {
		t.Error("计费请求不应带 X-Agent-Intent / X-Agent-Purpose")
	}
	// UA 与归属头仍要在（缺 UA 会暴露 Go 默认值，是更明显的破绽）
	if m["User-Agent"] == "" {
		t.Error("计费请求必须带 User-Agent")
	}
	if m["X-Product"] != "WorkBuddy" {
		t.Errorf("计费归属头应与 chat 一致，实际 X-Product=%q", m["X-Product"])
	}
	if m["Accept-Language"] != "zh-CN" {
		t.Errorf("国区计费语言头应为 zh-CN，实际 %q", m["Accept-Language"])
	}
	// 空 UA 哨兵已废弃，不应再出现
	if _, ok := m["User-Agent-Empty"]; ok {
		t.Error("User-Agent-Empty 哨兵不应再出现（已改为直接发真 UA）")
	}
}

// TestWorkBuddyCredentialParse 凭据解析（JSON / 裸 token）
func TestWorkBuddyCredentialParse(t *testing.T) {
	// 裸 token
	c := WorkBuddyParseCredential("eyJhbGci.xxx.yyy")
	if c == nil || c.AccessToken != "eyJhbGci.xxx.yyy" {
		t.Fatal("裸 token 解析失败")
	}
	// 完整 JSON
	j := `{"accessToken":"a1","refreshToken":"r1","uid":"u1","domain":"www.workbuddy.ai","expiresAtMs":1796112000000}`
	c2 := WorkBuddyParseCredential(j)
	if c2 == nil || c2.AccessToken != "a1" || c2.RefreshToken != "r1" || c2.Domain != "www.workbuddy.ai" {
		t.Fatalf("JSON 解析失败: %+v", c2)
	}
	// 序列化往返
	s := WorkBuddySerializeCredential(c2)
	var back map[string]any
	if err := json.Unmarshal([]byte(s), &back); err != nil {
		t.Fatalf("序列化结果不是合法 JSON: %s", s)
	}
	if back["accessToken"] != "a1" {
		t.Error("序列化丢字段")
	}
}

// TestWorkBuddyDeviceStable 设备标识按账号派生且稳定
func TestWorkBuddyDeviceStable(t *testing.T) {
	a := testApp(t)
	m1, s1 := a.relayDeviceWorkBuddy("user-a")
	m2, s2 := a.relayDeviceWorkBuddy("user-a")
	m3, _ := a.relayDeviceWorkBuddy("user-b")

	if m1 == "" || s1 == "" {
		t.Skip("设备盐不可用（runtime/relay-device.json 无法创建）")
	}
	if m1 != m2 || s1 != s2 {
		t.Error("同一账号的设备标识必须稳定")
	}
	if m1 == m3 {
		t.Error("不同账号必须派生不同设备标识（一台设备一个账号）")
	}
	if len(m1) != 36 || len(s1) != 36 {
		t.Errorf("WorkBuddy 设备 ID 必须是 36 位十六进制，实际 machine=%d session=%d", len(m1), len(s1))
	}
	t.Logf("user-a machine=%s", m1[:12])
}

// TestLiveWorkBuddy 真实调用 WorkBuddy 上游（消耗少量额度）
func TestLiveWorkBuddy(t *testing.T) {
	if testing.Short() {
		t.Skip("short mode")
	}
	a := testApp(t)
	// 找启用的 workbuddy 源
	var src map[string]any
	for _, s := range a.SourcesEnabled() {
		if strOf(s, "protocol") == "workbuddy" {
			src = s
			break
		}
	}
	if src == nil {
		t.Skip("no workbuddy source")
	}
	keys := a.SourceKeysEnabled(intOf(src, "id"))
	if len(keys) == 0 {
		t.Skip("no workbuddy keys")
	}
	key := a.KeyDecrypt(strOf(keys[0], "key_value"))
	if key == "" {
		t.Fatal("密钥解密失败")
	}
	models := jsonStrings(strOf(src, "models"))
	if len(models) == 0 {
		t.Skip("no models")
	}
	t.Logf("源=%s 模型=%s", strOf(src, "name"), models[0])

	src = copyMap(src)
	src["_key_id"] = intOf(keys[0], "id")
	up, err := a.BuildRequest(src, key, map[string]any{
		"model":      models[0],
		"messages":   []any{map[string]any{"role": "user", "content": "hi"}},
		"max_tokens": 16,
	}, false)
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	t.Logf("URL=%s", up.URL)
	res := a.ForwardOnce(src, up, false)
	if res.Err != nil {
		t.Fatalf("forward: %v", res.Err)
	}
	t.Logf("HTTP %d in %v, body %d bytes", res.HTTP, res.Duration, len(res.Body))
	if res.HTTP != 200 {
		t.Logf("body: %.400s", string(res.Body))
		t.Fatalf("非 200，WorkBuddy 请求未打通")
	}
	// 必须是 SSE（上游只走流式）
	if !strings.Contains(string(res.Body), "data:") && !strings.Contains(string(res.Body), "chunk") {
		t.Logf("响应前 300 字节: %.300s", string(res.Body))
	}
	t.Log("WorkBuddy 渠道打通")
}
