// 策略类拒绝的换源判定测试（层 1：400 不再一律短路）。
//
// 判据必须两头都钉住：认得出的策略拒绝要换源；真正的参数错**不能**换源，
// 否则一个写错的请求会在 3 个源上各撞一次、每源再试到多把 key。
package app

import (
	"testing"
	"time"
)

// TestPolicyRejectBody 白名单判定
func TestPolicyRejectBody(t *testing.T) {
	app := noSettingsApp()
	cases := []struct {
		body string
		want bool
	}{
		{`{"code":11-128,"msg":"Illegal API invocation from an unapproved channel"}`, true},
		{`{"code":11-128,"msg":"conversation id missing"}`, true},
		{`{"error":{"message":"invalid_parameter: messages[0].role must be one of"},"code":"400"}`, false},
		{`{"error":{"message":"context length exceeded"}}`, false},
		{"", false},
	}
	for _, c := range cases {
		if got := app.isPolicyRejectBody([]byte(c.body)); got != c.want {
			t.Fatalf("%q 判定错误：got %v want %v", c.body, got, c.want)
		}
	}
	// settings 里补充的签名同样生效（热加载通道），且统一转小写
	if got := parsePolicyRejectSignatures(`["Blocked By Policy",""]`); len(got) != 1 || got[0] != "blocked by policy" {
		t.Fatalf("额外签名没被归一化：%+v", got)
	}
}

// TestDispatchOutcomePolicyRejectStopsSource 策略拒绝的处置：停本源、换源、不冷却账号
//
// 三条都必须钉住：
//   - stop=true  → 不再用同一源的其它账号白撞（判据是内容，换号必同样被拒）
//   - done=nil   → 不能短路成终态，否则外层拿不到换源机会
//   - 不计 quota → 账号本身没问题，冷却它等于冤枉一个干净账号
func TestDispatchOutcomePolicyRejectStopsSource(t *testing.T) {
	app := noSettingsApp()
	src := map[string]any{"id": 79}
	sk := map[string]any{"id": 801}
	at := &AttemptResult{HTTP: 400,
		Body: []byte(`{"code":11-128,"msg":"Illegal API invocation from an unapproved channel"}`)}
	st := keySkipState{}
	var codes []int
	netFail := 0
	done, stop, passFail := app.dispatchOutcome(src, sk, at, outcomeSourceReject, nil, &st, &codes, &netFail)
	if done != nil {
		t.Fatal("策略拒绝被当成终态短路了，外层失去了换源机会")
	}
	if !stop {
		t.Fatal("没有停掉本源剩余密钥，会白撞同一份内容")
	}
	if passFail != at || passFail.LastKey["id"] != 801 {
		t.Fatalf("失败结果没记到最后一试的 key：%+v", passFail)
	}
	if len(codes) != 1 || codes[0] != 400 {
		t.Fatalf("本轮状态码没记录：%v", codes)
	}
	if st.quotaHits != 0 {
		t.Fatalf("策略拒绝不该记成额度命中：%d", st.quotaHits)
	}
	// 换号/等待都不会让内容策略拒绝变好，不该挂起重试
	if shouldRetryRound(1, codes, time.Now().Add(time.Minute)) {
		t.Fatal("策略拒绝不应挂起重试")
	}
}
