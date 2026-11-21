package app

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

// TestTraeMessages 消息转换三处硬性要求
func TestTraeMessages(t *testing.T) {
	in := []any{
		map[string]any{"role": "system", "content": "你是助手"},
		map[string]any{"role": "user", "content": "hi"},
		map[string]any{"role": "assistant", "content": nil, "reasoning_content": "思考",
			"tool_calls": []any{map[string]any{
				"id": "c1", "function": map[string]any{"name": "f", "arguments": `{"a":1}`}}}},
		map[string]any{"role": "assistant", "content": nil}, // 空 assistant 应丢弃
	}
	out := traeMessages(in)
	if len(out) != 3 {
		t.Fatalf("空 assistant 应被丢弃，实际 %d 条", len(out))
	}
	// content 必须是数组
	for i, m := range out {
		mm := m.(map[string]any)
		if s, ok := mm["content"].(string); ok {
			t.Errorf("第 %d 条 content 仍是字符串: %q", i, s)
		}
	}
	// assistant 的 reasoning_content 必须剔除
	a1 := out[2].(map[string]any)
	if _, has := a1["reasoning_content"]; has {
		t.Error("reasoning_content 必须剔除")
	}
	// tool_calls 内必须是 function_call
	tcs := a1["tool_calls"].([]any)
	tc := tcs[0].(map[string]any)
	if _, has := tc["function"]; has {
		t.Error("必须改名为 function_call，不能保留 function")
	}
	fc, ok := tc["function_call"].(map[string]any)
	if !ok {
		t.Fatal("缺少 function_call")
	}
	if fc["name"] != "f" || fc["arguments"] != `{"a":1}` {
		t.Errorf("function_call 内容错误: %+v", fc)
	}
	b, _ := json.Marshal(out)
	t.Logf("转换结果: %s", b)
}

// TestTraeEffortLevel 档位映射
func TestTraeEffortLevel(t *testing.T) {
	cases := map[string]string{
		"low": "light", "minimal": "light", "medium": "high", "high": "high",
		"xhigh": "extra_high", "max": "extra_high", "extra_high": "extra_high",
		"light": "light",
	}
	for in, want := range cases {
		got := traeEffortLevel(in)
		if got == nil || *got != want {
			t.Errorf("effort(%q) = %v, want %q", in, got, want)
		}
	}
	// 未知档位返回 nil（不设置）
	if traeEffortLevel("ultra") != nil {
		t.Error("未知档位应返回 nil")
	}
}

// TestTraeGatewayWhitelist 网关白名单（防凭据篡改指向内网）
func TestTraeGatewayWhitelist(t *testing.T) {
	ok := []string{"https://trae-api-cn.mchost.guru", "https://api.trae.cn"}
	for _, u := range ok {
		if !traeGatewayAllowed(u) {
			t.Errorf("应放行: %s", u)
		}
	}
	bad := []string{"http://127.0.0.1:8080", "http://169.254.169.254", "https://evil.com", "http://192.168.1.1"}
	for _, u := range bad {
		if traeGatewayAllowed(u) {
			t.Errorf("必须拒绝: %s", u)
		}
	}
}

// TestTraeCredential 凭据解析与过期判定
func TestTraeCredential(t *testing.T) {
	good := `{"token":"jwt.x.y","gateway":"https://trae-api-cn.mchost.guru","appId":"app1","userId":"u1","expiresAtMs":9999999999999}`
	c := TraeParseCredential(good)
	if c == nil {
		t.Fatal("合法凭据解析失败")
	}
	if TraeCredentialError(c) != "" {
		t.Errorf("未过期凭据不应报错: %s", TraeCredentialError(c))
	}
	// 缺字段
	if TraeParseCredential(`{"token":"x"}`) != nil {
		t.Error("缺 gateway/appId 应返回 nil")
	}
	// 已过期
	expired := TraeParseCredential(`{"token":"x","gateway":"https://api.trae.cn","appId":"a","expiresAtMs":1}`)
	if msg := TraeCredentialError(expired); !strings.Contains(msg, "已过期") {
		t.Errorf("过期凭据应给出明确提示，实际: %q", msg)
	}
}

// TestTraeDeviceID Scoped 设备号
func TestTraeDeviceIDScoped(t *testing.T) {
	a := testApp(t)
	d1 := a.relayDeviceTrae("user-a")
	d2 := a.relayDeviceTrae("user-b")
	if d1 == "" {
		t.Skip("设备盐不可用")
	}
	if d1 == d2 {
		t.Error("不同账号必须派生不同设备号")
	}
	if len(d1) != 16 {
		t.Errorf("Trae 设备号必须是 16 位，实际 %d", len(d1))
	}
	for _, c := range d1 {
		if c < '0' || c > '9' {
			t.Fatalf("Trae 设备号必须是纯数字: %s", d1)
		}
	}
}

// TestTraeTrim 上下文裁剪
func TestTraeTrim(t *testing.T) {
	msgs := []any{
		map[string]any{"role": "system", "content": "S"},
		map[string]any{"role": "user", "content": strings.Repeat("a", 500)},
		map[string]any{"role": "assistant", "content": strings.Repeat("b", 500)},
		map[string]any{"role": "user", "content": "最新问题"},
	}
	// 预算充足：不裁剪
	if got := TraeTrimMessages(msgs, 100000); len(got) != 4 {
		t.Errorf("预算充足不应裁剪，实际 %d", len(got))
	}
	// 预算紧张（total≈1077，设 600 强制裁剪）：保留 system + 最新
	got := TraeTrimMessages(msgs, 600)
	if len(got) >= 4 {
		t.Errorf("预算紧张应裁剪，实际 %d 条", len(got))
	}
	if m, ok := got[0].(map[string]any); !ok || m["role"] != "system" {
		t.Error("必须保留首条 system")
	}
	last, _ := got[len(got)-1].(map[string]any)
	if last["content"] != "最新问题" {
		t.Errorf("必须保留最新消息，实际 %v", last["content"])
	}
	t.Logf("裁剪后 %d 条（原 4 条）", len(got))
}

// TestLiveTrae 真实调用 Trae 上游
func TestLiveTrae(t *testing.T) {
	a := testApp(t)
	var src map[string]any
	for _, s := range a.SourcesEnabled() {
		if strOf(s, "protocol") == "trae" {
			src = s
			break
		}
	}
	if src == nil {
		t.Skip("no trae source")
	}
	keys := a.SourceKeysEnabled(intOf(src, "id"))
	if len(keys) == 0 {
		t.Skip("no trae keys")
	}
	key := a.KeyDecrypt(strOf(keys[0], "key_value"))
	cred := TraeParseCredential(key)
	if cred == nil {
		t.Fatalf("凭据解析失败（明文长度=%d 前缀=%.20s）", len(key), key)
	}
	t.Logf("凭据: gateway=%s appId=%.12s userId=%s expiresAtMs=%v",
		strOf(cred, "gateway"), strOf(cred, "appId"), strOf(cred, "userId"), cred["expiresAtMs"])
	if msg := TraeCredentialError(cred); msg != "" {
		t.Fatalf("凭据不可用: %s", msg)
	}
	models := jsonStrings(strOf(src, "models"))
	if len(models) == 0 {
		t.Skip("no models")
	}
	src = copyMap(src)
	src["_key_id"] = intOf(keys[0], "id")
	up, err := a.BuildRequest(src, key, map[string]any{
		"model":      models[0],
		"messages":   []any{map[string]any{"role": "user", "content": "hi"}},
		"max_tokens": 16,
	}, true)
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	t.Logf("URL=%s 头数=%d", up.URL, len(up.Headers))
	for _, h := range up.Headers {
		if h.Name == "Authorization" {
			t.Logf("Authorization=%.30s...", h.Value)
		}
	}
	res := a.ForwardOnce(src, up, true)
	if res.Err != nil {
		t.Fatalf("forward: %v", res.Err)
	}
	t.Logf("HTTP %d in %v", res.HTTP, res.Duration)
	if res.HTTP != 200 {
		t.Fatalf("非 200，Trae 未打通")
	}
	if res.StreamBody != nil {
		defer res.StreamBody.Close()
		buf := make([]byte, 2048)
		n, _ := res.StreamBody.Read(buf)
		t.Logf("SSE 前 %d 字节: %.300s", n, string(buf[:n]))
	} else {
		t.Logf("body: %.300s", string(res.Body))
	}
	t.Log("Trae 渠道打通")
}

func TestTraeAccountBaseForGateway(t *testing.T) {
	cases := []struct{ gateway, want string }{
		// CN 推理网关 → CN 账号网关
		{"https://trae-api-cn.mchost.guru", "https://api.trae.cn"},
		// 国际版推理网关 → 国际版账号网关（写死 CN 会让国际账号积分/签到全 404）
		{"https://coresg-normal.trae.ai", "https://growsg-normal.trae.ai"},
		// 其它 trae.ai 子域也归国际版
		{"https://solo.trae.cn", "https://api.trae.cn"},
		// 无法识别 → 空串（不猜，调用方保留已有值/走缺省）
		{"", ""},
		{"not a url ::", ""},
	}
	for _, c := range cases {
		if got := traeAccountBaseForGateway(c.gateway); got != c.want {
			t.Errorf("traeAccountBaseForGateway(%q) = %q, want %q", c.gateway, got, c.want)
		}
	}
	// 国际版域名必须在网关白名单内，否则凭据会被安全策略直接拒绝
	for _, h := range []string{"coresg-normal.trae.ai", "growsg-normal.trae.ai", "solo.trae.cn"} {
		if !traeHostAllowed(h) {
			t.Errorf("国际版域名 %s 应在白名单内", h)
		}
	}
	// 第三方域名必须被拒（防凭据被重定向到攻击者服务器）
	for _, h := range []string{"evil.com", "trae.ai.evil.com", "127.0.0.1"} {
		if traeHostAllowed(h) {
			t.Errorf("第三方域名 %s 不应通过白名单", h)
		}
	}
}

func TestTraeParseRates(t *testing.T) {
	// 上游把 display_contact_config 藏成字符串化 JSON，要解一层
	contact := func(rate, discount, activity any) string {
		m := map[string]any{}
		if rate != nil {
			m["consumption_rate"] = map[string]any{"data": map[string]any{"rate": rate}}
		}
		if discount != nil {
			m["discount"] = map[string]any{"data": discount}
		}
		if activity != nil {
			m["activity_discount"] = map[string]any{"data": map[string]any{"current": activity}}
		}
		b, _ := json.Marshal(m)
		return string(b)
	}
	doc := map[string]any{
		"function_configs": []any{
			map[string]any{"config_info_list": []any{
				// 有 rate 也有活动价
				map[string]any{"config_name": "glm-5.3", "display_contact_config": contact(0.78, nil, map[string]any{"consumption_rate": 0.7})},
				// 只有会员折扣、没有 consumption_rate → 要退回 discount 里的价
				map[string]any{"config_name": "kimi-k3", "display_contact_config": contact(nil,
					map[string]any{"original_consumption_rate": 1.83, "consumption_rate": 1.5}, nil)},
				// 三个倍率都缺 → 跳过
				map[string]any{"config_name": "nope", "display_contact_config": contact(nil, nil, nil)},
				// config_name 为空 → 跳过
				map[string]any{"config_name": "", "display_contact_config": contact(1, nil, nil)},
				// display_contact_config 不是 JSON → 跳过
				map[string]any{"config_name": "bad", "display_contact_config": "not json"},
			}},
		},
	}
	got := TraeParseRates(doc)
	if len(got) != 2 {
		t.Fatalf("应解析出 2 个模型，实际 %d: %+v", len(got), got)
	}
	g := got["glm-5.3"]
	if g.Rate == nil || *g.Rate != 0.78 {
		t.Errorf("glm-5.3.rate = %v", g.Rate)
	}
	if g.RateActivity == nil || *g.RateActivity != 0.7 {
		t.Errorf("glm-5.3.rateActivity = %v", g.RateActivity)
	}
	// 没有 consumption_rate 时退回 discount.original_consumption_rate
	k := got["kimi-k3"]
	if k.Rate == nil || *k.Rate != 1.83 {
		t.Errorf("kimi-k3.rate = %v（应退回 original_consumption_rate）", k.Rate)
	}
	if k.RateDiscount == nil || *k.RateDiscount != 1.5 {
		t.Errorf("kimi-k3.rateDiscount = %v", k.RateDiscount)
	}
	// JSON 字段名必须是 PHP 那套（rate/rateDiscount/rateActivity），不能是 Go 的导出名
	b, _ := json.Marshal(g)
	for _, want := range []string{`"rate"`, `"rateDiscount"`, `"rateActivity"`} {
		if !strings.Contains(string(b), want) {
			t.Errorf("JSON 缺字段 %s: %s", want, b)
		}
	}
	for _, bad := range []string{`"Rate"`, `"RateDiscount"`} {
		if strings.Contains(string(b), bad) {
			t.Errorf("JSON 不应出现 Go 导出名 %s: %s", bad, b)
		}
	}
}

func TestTraeCatalogFunctions(t *testing.T) {
	// 三个固定槽位 + 凭据默认槽位，去重
	got := TraeCatalogFunctions(map[string]any{"function": "custom_fn"})
	want := []string{"solo_agent", "chat_v3", "builder_v3", "custom_fn"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got=%v want=%v", got, want)
	}
	// 凭据槽位与固定槽位重复时不能重复查询（上游延迟对数量非线性）
	got = TraeCatalogFunctions(map[string]any{"function": "solo_agent"})
	if len(got) != 3 {
		t.Errorf("重复槽位应去重，got=%v", got)
	}
}

func TestTraeFallbackModels(t *testing.T) {
	models := TraeFallbackModels()
	if len(models) != 10 {
		t.Errorf("兜底名单应为 10 个，实际 %d", len(models))
	}
	// 内部 ID 与显示名必须都对上（IDE 显示 DeepSeek-V4.1-Flash，内部 ID 是 DeepSeek-V4-Flash）
	if models[0][0] != "DeepSeek-V4-Flash" || models[0][1] != "DeepSeek-V4.1-Flash" {
		t.Errorf("首项错误: %v", models[0])
	}
}
