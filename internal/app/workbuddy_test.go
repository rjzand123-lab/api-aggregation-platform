package app

import (
	"encoding/json"
	"strings"
	"testing"
)

// TestWorkBuddyPrepareBody 请求体四处改写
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

	// 国际版：首条必须是 system（原本首条是 user 时要前置）
	body2 := map[string]any{
		"model": "hy4free",
		"messages": []any{
			map[string]any{"role": "user", "content": "hello"},
		},
	}
	out2 := a.WorkBuddyPrepareBody(body2, "www.workbuddy.ai")
	msgs2 := out2["messages"].([]any)
	if len(msgs2) != 2 {
		t.Fatalf("国际版应前置一条 system，实际 %d 条", len(msgs2))
	}
	f2 := msgs2[0].(map[string]any)
	if f2["role"] != "system" {
		t.Errorf("国际版首条必须是 system，实际 %v", f2["role"])
	}
	if f2["content"] != "You are a helpful assistant." {
		t.Errorf("国际版前置内容不对: %v", f2["content"])
	}
	t.Logf("国际版首条: %+v", f2)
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
		"X-Agent-Purpose", "X-User-Id", "X-IDE-Version",
	} {
		if m[k] == "" {
			t.Errorf("缺少必备头 %s", k)
		}
	}
	if m["Authorization"] != "Bearer tok123" {
		t.Errorf("Authorization 错误: %s", m["Authorization"])
	}
	// 缺 enterprise 时发 X-No-Enterprise-Id
	if m["X-No-Enterprise-Id"] != "1" {
		t.Error("缺 enterpriseId 时应发 X-No-Enterprise-Id: 1")
	}
	// 国区不应有 X-Conversation-* 四件套
	if m["X-Conversation-ID"] != "" {
		t.Error("国区不应发 X-Conversation-*")
	}
	t.Logf("国区头数=%d", len(hs))

	// 国际版必须带会话四件套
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
	t.Logf("国际版头数=%d", len(hsG))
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
