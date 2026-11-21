package app

// Qoder 账号侧（额度 + 每日活动）的单元测试。
//
// 重点覆盖三件最容易写错、且错了不会报错只会「静默显示成正常」的事：
//   - OpenAPI 账号侧必须用 Cosy-ClientType=10（用 5 时活动接口返回空文档，
//     与「账号真没活动」无法区分）
//   - 额度要把 addOnQuota（加油包）合并进 userQuota，否则 0/0 会被当成不限量
//   - 活动判定必须优先看 campaigns[] 的逐条 claimStatus，且「已领」与「没活动」
//     要分成 already / unsupported 两支（混了会显示「已签到」却看不到积分变化）
//
// 期望值来自插件的等价实现与本机实测响应形状，不是凭记忆写的。

import (
	"strings"
	"testing"
)

func TestQoderAccountHeadersUseClientType10(t *testing.T) {
	headers := qoderAccountHeaders("jt-abcdefgh")
	got := map[string]string{}
	for _, h := range headers {
		got[h.Name] = h.Value
	}
	if got["Cosy-ClientType"] != "10" {
		t.Errorf("账号侧 Cosy-ClientType 必须为 10（用 5 会导致签到活动恒为空），实际 %q", got["Cosy-ClientType"])
	}
	if got["Authorization"] != "Bearer jt-abcdefgh" {
		t.Errorf("Authorization 头不对：%q", got["Authorization"])
	}
	// 与 OpenAPI 另一条线（PAT 交换/刷新）的值必须不同，避免有人"统一"成一份
	if QoderOpenAPIClientType == "10" {
		t.Error("PAT 交换那条线的 Cosy-ClientType 不应被改成 10")
	}
}

func TestQoderShapeAccountUsageMergesAddOn(t *testing.T) {
	// 实测形状：personal_standard 账号 userQuota 是 0/0，真正可用的是 addOnQuota
	doc := map[string]any{
		"displayMode": "normal",
		"qoderUsage": map[string]any{
			"userType":   "personal_standard",
			"userQuota":  map[string]any{"total": float64(0), "used": float64(0), "unit": "credits"},
			"addOnQuota": map[string]any{"total": float64(100), "used": float64(20)},
		},
	}
	s, ok := qoderShapeAccountUsage(doc)
	if !ok {
		t.Fatal("解析失败")
	}
	if s.Total == nil || *s.Total != 100 {
		t.Errorf("总额应为 userQuota+addOnQuota=100，实际 %v", s.Total)
	}
	if s.Used == nil || *s.Used != 20 {
		t.Errorf("已用应为 20，实际 %v", s.Used)
	}
	if s.Remaining == nil || *s.Remaining != 80 {
		t.Errorf("剩余应为 80，实际 %v", s.Remaining)
	}
	if s.Unlimited {
		t.Error("总额 100 不应判定为不限量（只读 userQuota 时才会误判）")
	}
	if s.Percentage == nil || *s.Percentage != 0.2 {
		t.Errorf("占比应为 0.2，实际 %v", s.Percentage)
	}
}

func TestQoderShapeAccountUsageEnterprise(t *testing.T) {
	doc := map[string]any{"displayMode": "enterprise"}
	if _, ok := qoderShapeAccountUsage(doc); ok {
		t.Error("企业账号没有可用数字，不应解析成成功")
	}
}

func TestQoderShapeLegacyQuotaPercentageNormalize(t *testing.T) {
	// 备用接口有的实现给 0..100 的百分数，必须统一成 0..1
	doc := map[string]any{"userQuota": map[string]any{
		"total": float64(200), "used": float64(50), "percentage": float64(25),
	}}
	s, ok := qoderShapeLegacyQuota(doc)
	if !ok {
		t.Fatal("解析失败")
	}
	if s.Percentage == nil || *s.Percentage != 0.25 {
		t.Errorf("percentage=25 应归一为 0.25，实际 %v", s.Percentage)
	}
	if s.Remaining == nil || *s.Remaining != 150 {
		t.Errorf("剩余应由 total-used 推出 150，实际 %v", s.Remaining)
	}
}

func TestQoderCampaignClassify(t *testing.T) {
	// 场景 1：有可领活动 → 应给出 CampAIn 与奖励数额
	doc := map[string]any{
		"showCampaign": true,
		"claimable":    true,
		"campaigns": []any{
			map[string]any{
				"actionType": "CLAIM_BENEFIT", "claimStatus": "CLAIMABLE", "campaignId": "c-1",
				"benefit": map[string]any{"kind": "CREDITS", "amount": float64(100)},
			},
		},
	}
	st := classifyQoderCampaign(doc)
	if st.Campaign == nil || st.Campaign.ID != "c-1" {
		t.Fatalf("应识别出可领取活动 c-1，实际 %+v", st.Campaign)
	}
	if st.Campaign.Reward == nil || *st.Campaign.Reward != 100 {
		t.Errorf("奖励应为 100，实际 %v", st.Campaign.Reward)
	}
	if !st.Claimable {
		t.Error("有可领活动时 Claimable 必须为 true")
	}

	// 场景 2：今天已领（CLAIMED）→ already 而不是「没活动」
	claimed := classifyQoderCampaign(map[string]any{
		"showCampaign": true,
		"campaigns": []any{
			map[string]any{"actionType": "CLAIM_BENEFIT", "claimStatus": "CLAIMED", "campaignId": "c-1"},
		},
	})
	if claimed.Campaign != nil {
		t.Error("已领状态下不应再给出可领取活动")
	}
	if !claimed.ClaimedToday {
		t.Error("应标记 ClaimedToday（否则会被误判成 unsupported）")
	}

	// 场景 3：压根没有活动 → ClaimedToday 与 Campaign 都为空
	none := classifyQoderCampaign(map[string]any{"showCampaign": false, "campaigns": []any{}})
	if none.Campaign != nil || none.ClaimedToday {
		t.Error("没有活动时不应给出活动或已领标记")
	}

	// 场景 4：非「领奖励」类活动要忽略（不能当成签到）
	other := classifyQoderCampaign(map[string]any{
		"showCampaign": true,
		"campaigns": []any{
			map[string]any{"actionType": "SOMETHING_ELSE", "claimStatus": "CLAIMABLE", "campaignId": "x"},
		},
	})
	if other.Campaign != nil {
		t.Error("非 CLAIM_BENEFIT 的活动不应被视为签到目标")
	}
}

func TestQoderAccountProtocolRegistered(t *testing.T) {
	// qoder 必须进账号清单：否则 cron 永远不刷它的积分/签到（此前 SQL 写死 trae/workbuddy）
	if !RelayAccountSupported("qoder") {
		t.Error("qoder 必须出现在 RelayAccountSupported 清单里")
	}
	if !RelayAccountSupported("trae") || !RelayAccountSupported("workbuddy") {
		t.Error("既有渠道不应被移出清单")
	}
	if RelayAccountSupported("iflow") {
		t.Error("未实现账号能力的渠道不应被列入")
	}
	// cron 的 SQL 清单必须与 Go 清单同源，不能各写一份
	if !strings.Contains(relayAccountProtocolSQL, "'qoder'") {
		t.Errorf("cron 选源 SQL 的协议清单必须包含 qoder，实际 %q", relayAccountProtocolSQL)
	}
}

func TestQoderAccountKeyUsesUID(t *testing.T) {
	// qoder 的账号标识必须取 uid：PAT 交换会重签 token，
	// 用内容指纹当标识会让续期后变成「另一个账号」，积分与签到历史断裂。
	plain := `{"token":"jt-aaaaaaaa","refreshToken":"jrt-bbbbbbbb","uid":"user-42","machineId":"m-1"}`
	if got := RelayAccountKey("qoder", plain); got != "user-42" {
		t.Errorf("qoder 账号标识应取 uid，实际 %q", got)
	}
	// uid 相同但 token 不同 → 同一账号
	rotated := `{"token":"jt-zzzzzzzz","refreshToken":"jrt-yyyyyyyy","uid":"user-42"}`
	if RelayAccountKey("qoder", plain) != RelayAccountKey("qoder", rotated) {
		t.Error("token 轮换后账号标识不应变化")
	}
}
