// 调度审计测试：采样规则、失败 100%、截断标记、查询构造与脱敏（离线）。
package app

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestDispatchAuditSampled(t *testing.T) {
	cases := []struct {
		failed bool
		sample int
		roll   int
		want   bool
	}{
		{true, 0, 99, true},
		{true, 1, 99, true},
		{false, 0, 0, false},
		{false, 1, 0, true},
		{false, 1, 1, false},
		{false, 50, 49, true},
		{false, 50, 50, false},
		{false, 100, 99, true},
	}
	for _, c := range cases {
		if got := dispatchAuditSampled(c.failed, c.sample, c.roll); got != c.want {
			t.Fatalf("sampled(failed=%v sample=%d roll=%d)=%v want %v", c.failed, c.sample, c.roll, got, c.want)
		}
	}
}

func TestDispatchAuditSampleSetting(t *testing.T) {
	// 无缓存/无 DB 的最小 App：读注册表默认 1
	if got := noSettingsApp().DispatchAuditSample(); got != 1 {
		t.Fatalf("默认采样百分比应为 1，实际 %d", got)
	}
}

func TestDispatchAuditJSONTruncation(t *testing.T) {
	items := make([]map[string]any, 0, 40)
	for i := 0; i < 40; i++ {
		items = append(items, map[string]any{
			"channel_id": i, "detail": strings.Repeat("x", 80),
		})
	}
	// 未超长：保持数组
	small := dispatchAuditJSON(items[:1], dispatchAuditJSONLimit)
	if strings.Contains(small, "truncated") {
		t.Fatalf("未超长不应带 truncated：%s", small)
	}
	var arr []map[string]any
	if err := json.Unmarshal([]byte(small), &arr); err != nil || len(arr) != 1 {
		t.Fatalf("未截断应为合法数组：%s err=%v", small, err)
	}
	// 超长：截断并标记 truncated:true，仍是合法 JSON
	big := dispatchAuditJSON(items, 300)
	if len(big) > 300 {
		t.Fatalf("截断后仍超长：%d", len(big))
	}
	var obj map[string]any
	if err := json.Unmarshal([]byte(big), &obj); err != nil {
		t.Fatalf("截断输出不是合法 JSON：%s err=%v", big, err)
	}
	if tr, _ := obj["truncated"].(bool); !tr {
		t.Fatalf("超长应标记 truncated:true：%s", big)
	}
	kept, _ := obj["items"].([]any)
	if len(kept) == 0 || len(kept) >= len(items) {
		t.Fatalf("应保留部分条目且少于总数：kept=%d total=%d", len(kept), len(items))
	}
}

func TestBuildDispatchDecisionRow(t *testing.T) {
	req := DispatchRequest{
		RequestID: "req-1", ClientKeyID: 9, PublicModel: "m", SessionID: "sess-1",
	}
	dec := DispatchDecision{
		Candidates: []DispatchCandidate{
			{ProviderID: 1, ChannelID: 2, AccountID: 3, AccountKey: "ak-3", Score: 0.8,
				StrategyRank: 90, Strategy: StrategyWeighted, ChannelWeight: 100, AccountWeight: 50,
				Cost: 0.5, LatencyMs: 120, SuccessRate: 0.9, Concurrency: 2, UpstreamModel: "up-m"},
		},
		Excluded: []DispatchExcluded{
			{Scope: "account", ID: 4, Reason: "cooldown", Detail: "冷却中"},
		},
		Chosen: &DispatchChoice{ProviderID: 1, ChannelID: 2, AccountID: 3, AccountKey: "ak-3",
			UpstreamModel: "up-m", Score: 0.8, Strategy: StrategyWeighted},
		Strategy: "capability,weighted", Reason: "strategy=weighted", UpstreamModel: "up-m",
		CapabilitySnapshotID: 77, SessionID: "sess-1",
	}
	row := buildDispatchDecisionRow(req, dec)
	if row["request_id"] != "req-1" || row["client_key_id"] != 9 || row["chosen_channel_id"] != 2 ||
		row["chosen_account_id"] != 3 || row["chosen_upstream_model"] != "up-m" ||
		row["capability_snapshot_id"] != int64(77) || row["session_id"] != "sess-1" ||
		row["strategy"] != "capability,weighted" {
		t.Fatalf("落库字段错误：%+v", row)
	}
	// 候选/排除 JSON 合法且不含凭据字段
	for _, col := range []string{"candidates_json", "excluded_json"} {
		s := row[col].(string)
		var v any
		if err := json.Unmarshal([]byte(s), &v); err != nil {
			t.Fatalf("%s 不是合法 JSON：%s err=%v", col, s, err)
		}
	}
	if strings.Contains(row["candidates_json"].(string), "key_value") {
		t.Fatal("审计候选不应包含凭据")
	}
	// 无选择时 chosen 字段为 NULL
	row2 := buildDispatchDecisionRow(DispatchRequest{}, DispatchDecision{Reason: "no_candidate:cooldown×1"})
	if row2["chosen_channel_id"] != nil || row2["chosen_account_id"] != nil || row2["capability_snapshot_id"] != nil {
		t.Fatalf("无选择应写 NULL：%+v", row2)
	}
}

func TestWriteDispatchDecisionNoDB(t *testing.T) {
	if id := noSettingsApp().WriteDispatchDecision(DispatchRequest{}, DispatchDecision{}); id != 0 {
		t.Fatalf("无 DB 应返回 0，实际 %d", id)
	}
	if rows := noSettingsApp().ListDispatchDecisions(nil); rows != nil {
		t.Fatalf("无 DB 查询应返回 nil，实际 %+v", rows)
	}
}

func TestDispatchDecisionQueryFilters(t *testing.T) {
	q, args := dispatchDecisionQuery(map[string]any{
		"request_id": "r1", "channel_id": 5, "account_id": float64(7), "strategy": "weighted",
		"session_id": "s1", "from": "2026-01-01 00:00:00", "to": "2026-01-02 00:00:00",
		"limit": 999, "offset": 10,
	})
	for _, col := range []string{"request_id = ?", "chosen_channel_id = ?", "chosen_account_id = ?",
		"strategy = ?", "session_id = ?", "created_at >= ?", "created_at <= ?", "ORDER BY id DESC LIMIT ? OFFSET ?"} {
		if !strings.Contains(q, col) {
			t.Fatalf("查询缺少条件 %q：%s", col, q)
		}
	}
	if strings.Contains(q, "r1") || strings.Contains(q, "s1") {
		t.Fatalf("过滤值必须参数化，不能拼进 SQL：%s", q)
	}
	if len(args) != 9 {
		t.Fatalf("参数个数错误：got %d args=%v", len(args), args)
	}
	if args[len(args)-2] != 200 || args[len(args)-1] != 10 {
		t.Fatalf("limit 应夹紧到 200、offset 保留：%v", args)
	}
	// 非法/空过滤不影响查询可执行
	q2, args2 := dispatchDecisionQuery(map[string]any{"limit": -5, "offset": -1})
	if strings.Contains(q2, "WHERE") || len(args2) != 2 {
		t.Fatalf("空过滤应无 WHERE 且仅带 limit/offset：%s args=%v", q2, args2)
	}
	if args2[0] != dispatchAuditDefaultLimit || args2[1] != 0 {
		t.Fatalf("默认 limit/offset 错误：%v", args2)
	}
}

func TestDispatchSanitizeRow(t *testing.T) {
	row := map[string]any{
		"id": 1, "request_id": "r1", "key_value": "secret", "api_key": "sk-x",
		"authorization": "Bearer x", "session_token": "tok", "candidates_json": "[]",
	}
	out := dispatchSanitizeRow(row)
	for _, banned := range []string{"key_value", "api_key", "authorization", "session_token"} {
		if _, ok := out[banned]; ok {
			t.Fatalf("脱敏失败，仍含 %s：%+v", banned, out)
		}
	}
	if out["request_id"] != "r1" || out["candidates_json"] != "[]" {
		t.Fatalf("正常字段被误删：%+v", out)
	}
}
