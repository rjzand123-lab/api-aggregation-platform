// 设备码登录相关测试（Kiro / WorkBuddy）。
//
// 覆盖纯逻辑：键生成、凭据构造、状态校验、探测判定。
// 不发起真实网络请求（设备码登录需要管理员操作，端到端由前端触发）。
package app

import (
	"strings"
	"testing"
)

// ---------------------------------------------------------------- Kiro

// TestKiroPendingKey 设备码暂存键用哈希，不落明文
func TestKiroPendingKey(t *testing.T) {
	key := kiroPendingKey("ABC123XYZ")
	if !strings.HasPrefix(key, "kiro_dev_") {
		t.Errorf("键前缀不对: %s", key)
	}
	// 相同输入必须得到相同键
	if kiroPendingKey("ABC123XYZ") != key {
		t.Error("相同设备码必须得到相同键")
	}
	// 不同输入必须得到不同键
	if kiroPendingKey("ABC123XYZ1") == key {
		t.Error("不同设备码不能得到相同键")
	}
	// 键里不能出现明文设备码
	if strings.Contains(key, "ABC123XYZ") {
		t.Errorf("键里含明文设备码: %s", key)
	}
}

// TestKiroRegionValid region 白名单校验
func TestKiroRegionValid(t *testing.T) {
	cases := []struct {
		region string
		want   bool
	}{
		{"us-east-1", true},
		{"eu-west-2", true},
		{"ap-southeast-1", true},
		{"", false},
		{"us-east", false},
		{"us-east-1-extra", false},
		{"NOT-A-REGION", false},
		{"1-2-3", false},
	}
	for _, c := range cases {
		if got := kiroRegionValid(c.region); got != c.want {
			t.Errorf("kiroRegionValid(%q) = %v, 期望 %v", c.region, got, c.want)
		}
	}
}

// TestKiroOIDCURL region 非法时回退默认
func TestKiroOIDCURL(t *testing.T) {
	url := KiroOIDCURL("/client/register", "bad-region")
	if !strings.Contains(url, "us-east-1") {
		t.Errorf("非法 region 应回退 us-east-1，实际: %s", url)
	}
	if !strings.HasPrefix(url, "https://oidc.") {
		t.Errorf("URL 前缀不对: %s", url)
	}

	url = KiroOIDCURL("/token", "eu-west-2")
	if !strings.Contains(url, "eu-west-2") {
		t.Errorf("合法 region 应保留，实际: %s", url)
	}
}

// TestKiroCredentialFromToken 从 token 响应构造凭据
func TestKiroCredentialFromToken(t *testing.T) {
	a := testApp(t)
	pending := &kiroPending{
		ClientID:     "cid-123",
		ClientSecret: "sec-456",
		Region:       "us-east-1",
	}
	j := map[string]any{
		"accessToken":  "tok-abc",
		"refreshToken": "ref-def",
		"expiresIn":    3600.0,
	}
	cred := a.kiroCredentialFromToken(j, pending)

	if cred.ClientID != "cid-123" {
		t.Errorf("ClientID 应来自 pending，实际 %s", cred.ClientID)
	}
	if cred.ClientSecret != "sec-456" {
		t.Errorf("ClientSecret 应来自 pending，实际 %s", cred.ClientSecret)
	}
	if cred.AccessToken != "tok-abc" {
		t.Errorf("AccessToken 不对: %s", cred.AccessToken)
	}
	if cred.RefreshToken != "ref-def" {
		t.Errorf("RefreshToken 不对: %s", cred.RefreshToken)
	}
	if cred.Region != "us-east-1" {
		t.Errorf("Region 应来自 pending，实际 %s", cred.Region)
	}
	// profileArn 留空，由路由层自举
	if cred.ProfileArn != "" {
		t.Errorf("ProfileArn 应留空待自举，实际 %s", cred.ProfileArn)
	}
	// expiresIn 为 3600，expiresAtMs 应是当前时间 + 3600 秒
	if cred.ExpiresAtMs <= 0 {
		t.Errorf("ExpiresAtMs 未正确设置: %d", cred.ExpiresAtMs)
	}
}

// TestKiroCredentialFromTokenSnakeCase 兼容 snake_case 字段
func TestKiroCredentialFromTokenSnakeCase(t *testing.T) {
	a := testApp(t)
	pending := &kiroPending{ClientID: "c", ClientSecret: "s", Region: "us-east-1"}
	j := map[string]any{
		"access_token":  "tok",
		"refresh_token": "ref",
	}
	cred := a.kiroCredentialFromToken(j, pending)
	if cred.AccessToken != "tok" || cred.RefreshToken != "ref" {
		t.Errorf("snake_case 未兼容: access=%s refresh=%s", cred.AccessToken, cred.RefreshToken)
	}
}

// ---------------------------------------------------------------- WorkBuddy

// TestWorkBuddyStateOK 登录 state 形状校验
func TestWorkBuddyStateOK(t *testing.T) {
	cases := []struct {
		state string
		want  bool
	}{
		{"abcdef0123456789abcdef0123", true},   // 24 位十六进制
		{"0123456789abcdef0123456789", true},   // 28 位
		{"a", false},                             // 太短
		{"", false},                              // 空
		{strings.Repeat("a", 19), false},        // 19 位太短
		{strings.Repeat("a", 20), true},         // 20 位边界
		{strings.Repeat("a", 64), true},         // 64 位边界
		{strings.Repeat("a", 65), false},        // 65 位太长
		{"has spaces in state", false},          // 含空格
		{"has_underscore", false},               // 含下划线（上游是十六进制串）
	}
	for _, c := range cases {
		if got := workbuddyStateOK(c.state); got != c.want {
			t.Errorf("workbuddyStateOK(%q) = %v, 期望 %v", c.state, got, c.want)
		}
	}
}

// TestWorkBuddyProbeEffortSentinel 哨兵值格式
func TestWorkBuddyProbeEffortSentinel(t *testing.T) {
	s := workbuddyProbeSentinel()
	if !strings.HasPrefix(s, "probe_sentinel_") {
		t.Errorf("哨兵值前缀不对: %s", s)
	}
	// 每次调用应不同
	if workbuddyProbeSentinel() == s {
		t.Error("哨兵值必须随机，不能每次都相同")
	}
}

// TestWorkBuddyProbeEfforts 档位候选完整
func TestWorkBuddyProbeEfforts(t *testing.T) {
	want := []string{"low", "medium", "high", "xhigh", "max"}
	if len(workbuddyProbeEfforts) != len(want) {
		t.Fatalf("档位候选数量不对: 实际 %d, 期望 %d", len(workbuddyProbeEfforts), len(want))
	}
	for i, w := range want {
		if workbuddyProbeEfforts[i] != w {
			t.Errorf("档位候选[%d] = %s, 期望 %s", i, workbuddyProbeEfforts[i], w)
		}
	}
}

// TestWorkBuddyProbeAccepted 探测接受判定
func TestWorkBuddyProbeAccepted(t *testing.T) {
	// 非 2xx 不算接受
	if workbuddyProbeAccepted(400, "") {
		t.Error("HTTP 400 不应算接受")
	}
	if workbuddyProbeAccepted(429, "rate limited") {
		t.Error("HTTP 429 不应算接受")
	}
	// 2xx 但空 body 不算接受
	if workbuddyProbeAccepted(200, "") {
		t.Error("空 body 不应算接受")
	}
	// 2xx 且有 SSE data 行算接受
	if !workbuddyProbeAccepted(200, "data: {\"choices\":[]}\ndata: [DONE]") {
		t.Error("带 SSE 的 200 应算接受")
	}
	// 2xx 但错误信封（code != 0）不算接受
	if workbuddyProbeAccepted(200, `{"code":11217,"msg":"login ing..."}`) {
		t.Error("code != 0 的错误信封不应算接受")
	}
	// 2xx 且 code = 0 算接受
	if !workbuddyProbeAccepted(200, `{"code":0,"data":{"choices":[]}}`) {
		t.Error("code = 0 应算接受")
	}
}

// TestWorkBuddyProbeIsEffortRejection 拒绝归因判定
func TestWorkBuddyProbeIsEffortRejection(t *testing.T) {
	// 限流/鉴权失败不能归因为 effort 非法
	if workbuddyProbeIsEffortRejection(429, "rate limited") {
		t.Error("429 不能归因为 effort 非法")
	}
	if workbuddyProbeIsEffortRejection(401, "unauthorized") {
		t.Error("401 不能归因为 effort 非法")
	}
	if workbuddyProbeIsEffortRejection(403, "forbidden") {
		t.Error("403 不能归因为 effort 非法")
	}
	// 明确提到 effort 非法的应算
	if !workbuddyProbeIsEffortRejection(400, `{"error":"unsupported effort: xhigh"}`) {
		t.Error("明确提到 effort 非法应算")
	}
	if !workbuddyProbeIsEffortRejection(200, `{"error":"invalid reasoning_effort"}`) {
		t.Error("200 但错误体提到 reasoning_effort 应算")
	}
	// 400 兜底
	if !workbuddyProbeIsEffortRejection(400, "some generic error") {
		t.Error("400 应兜底算 effort 非法")
	}
}

// TestWorkBuddyProbeReason 失败原因可读性
func TestWorkBuddyProbeReason(t *testing.T) {
	r := workbuddyProbeReason("baseline", 500, "", "connection refused")
	if !strings.Contains(r, "baseline") || !strings.Contains(r, "500") || !strings.Contains(r, "connection refused") {
		t.Errorf("原因拼接不完整: %s", r)
	}
	r = workbuddyProbeReason("level high", 400, `{"error":"bad"}`, "")
	if !strings.Contains(r, "level high") || !strings.Contains(r, "400") || !strings.Contains(r, "bad") {
		t.Errorf("原因拼接不完整: %s", r)
	}
}
