package httpsrv

// relay_sources 投影的契约测试。
//
// 原为「与 PHP relay_source_items() 逐字段对拍」，PHP 删除后对拍无从谈起，
// 该用例已移除。保留下来的两条单端断言仍然有效且更耐久：
//   - 凭据不泄漏：投影里绝不能出现明文 key / token
//   - 字段形状：前端依赖的键必须存在
//
// 值随数据库与上游变化，因此只断言结构与安全性质，不硬编码具体数值。

import (
	"encoding/json"
	"strings"
	"testing"

	"aiapigo/internal/app"
)

// goRelaySourceItems 用 Go 实现产出同一份 items
func goRelaySourceItems(t *testing.T, s *Server) []map[string]any {
	t.Helper()
	protocols := []string{"trae", "kiro", "workbuddy", "gemini-cli", "qoder", "qwen-code", "iflow"}
	ph := make([]string, len(protocols))
	args := make([]any, len(protocols))
	for i, p := range protocols {
		ph[i], args[i] = "?", p
	}
	rows, err := s.App.DB.Query(
		`SELECT id, name, protocol, status, tier, base_url, models, priority, user_id
		 FROM api_sources WHERE protocol IN (`+strings.Join(ph, ",")+`) ORDER BY priority ASC, id ASC`, args...)
	if err != nil {
		t.Fatalf("查询源失败: %v", err)
	}
	states := s.App.RelayStateAll()
	out := make([]map[string]any, 0, len(rows))
	for _, row := range rows {
		out = append(out, s.relaySourceItem(row, states))
	}
	return out
}

// TestRelaySourcesParity 与 PHP 逐字段对拍
func TestRelaySourcesNoCredentialLeak(t *testing.T) {
	s := testServer(t)
	for _, it := range goRelaySourceItems(t, s) {
		blob, _ := json.Marshal(it)
		for _, needle := range []string{"accessToken", "refreshToken", "key_value", "jrt-", "pt-", "sk-"} {
			if strings.Contains(string(blob), needle) {
				t.Errorf("源 %v 的投影里出现了疑似凭据片段 %q", it["id"], needle)
			}
		}
	}
}

// TestRelaySourceItemShape 不带数据库也能验证字段齐全（防止以后新增字段时漏改）
func TestRelaySourceItemShape(t *testing.T) {
	s := testServer(t)
	row := map[string]any{
		"id": 1, "name": "测试渠道", "protocol": "qoder", "status": 1,
		"priority": 100, "base_url": "https://example.com", "models": `["m1"]`,
	}
	it := s.relaySourceItem(row, map[int]map[string]app.RelayState{})
	for _, k := range []string{
		"id", "name", "protocol", "protocol_name", "account", "keys", "accounts",
		"credits_sum", "accounts_exhausted", "accounts_unknown", "base_url", "enabled",
		"key_count", "models", "model_rows", "model_count", "priority",
		"account_supported", "credits", "checkin",
	} {
		if _, ok := it[k]; !ok {
			t.Errorf("投影缺少前端要读的字段 %q", k)
		}
	}
	// qoder 必须被判为支持账号视图，否则列表里「合计/可用性」整列是「—」
	if it["account_supported"] != true {
		t.Error("qoder 渠道应支持账号视图")
	}
	if it["protocol_name"] == "qoder" {
		t.Error("protocol_name 应取登记表里的展示名，不能回退成协议 id")
	}
}

// ---------------------------------------------------------------- 小工具

// asSlice 把任意切片归一成 []any
//
// Go 侧投影用的是 []map[string]any，PHP oracle 解出来是 []any；
// 直接对 Go 值做 .([]any) 断言会恒失败（值不是 nil 但类型不符），
// 表现为「PHP 有 N 个账号、Go 有 0 个」这种假差异。
func asSlice(v any) []any {
	switch x := v.(type) {
	case []any:
		return x
	case []map[string]any:
		out := make([]any, len(x))
		for i := range x {
			out[i] = x[i]
		}
		return out
	}
	return nil
}

func creditsOf(m map[string]any) map[string]any {
	v, _ := m["credits"].(map[string]any)
	if v == nil {
		return map[string]any{}
	}
	return v
}

func checkinOf(m map[string]any) map[string]any {
	v, _ := m["checkin"].(map[string]any)
	if v == nil {
		return map[string]any{}
	}
	return v
}

// jsonEqual 按 JSON 语义比较（数字统一成 float64 再比，避免 int/float 误判）
func jsonEqual(a, b any) bool {
	ab, err1 := json.Marshal(a)
	bb, err2 := json.Marshal(b)
	if err1 != nil || err2 != nil {
		return false
	}
	var av, bv any
	if json.Unmarshal(ab, &av) != nil || json.Unmarshal(bb, &bv) != nil {
		return false
	}
	x, _ := json.Marshal(av)
	y, _ := json.Marshal(bv)
	return string(x) == string(y)
}

// absDiff 两个可能为 nil 的数值之差的绝对值（任一侧缺失视为 0）
func absDiff(a, b any) float64 {
	fa, _ := numOf(a)
	fb, _ := numOf(b)
	d := fa - fb
	if d < 0 {
		return -d
	}
	return d
}

func numOf(v any) (float64, bool) {
	switch x := v.(type) {
	case float64:
		return x, true
	case int:
		return float64(x), true
	case int64:
		return float64(x), true
	case nil:
		return 0, false
	}
	return 0, false
}
