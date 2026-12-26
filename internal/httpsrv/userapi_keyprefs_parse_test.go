package httpsrv

import (
	"encoding/json"
	"testing"
)

func TestParseCreateKeyPrefsDefaults(t *testing.T) {
	p, errMsg := parseCreateKeyPrefs(map[string]any{})
	if errMsg != "" {
		t.Fatalf("空请求不应报错: %s", errMsg)
	}
	if p.quota != 0 || p.trim != -1 || p.dsh != -1 {
		t.Fatalf("默认值不对: %+v", p)
	}
	if p.autoGen != 0 {
		t.Fatalf("平台生成会话 ID 默认值应为 0，实际 %d", p.autoGen)
	}
	var compat map[string]any
	if err := json.Unmarshal([]byte(p.compatJSON), &compat); err != nil {
		t.Fatalf("compat JSON 非法: %v", err)
	}
	if compat["mode"] != "convert_only" {
		t.Fatalf("默认字段兼容应为 convert_only，实际 %v", compat["mode"])
	}
}

func TestParseCreateKeyPrefsAllSet(t *testing.T) {
	body := map[string]any{
		"quota_limit":         12.5,
		"trim_accept":         1,
		"dsh_session_accept":  1,
		"auto_gen_session_id": 1,
		"compat": map[string]any{
			"mode": "ensure",
			"fields": map[string]any{
				"thinking": "drop",
			},
		},
	}
	p, errMsg := parseCreateKeyPrefs(body)
	if errMsg != "" {
		t.Fatalf("合法入参报错: %s", errMsg)
	}
	if p.quota != 12.5 || p.trim != 1 || p.dsh != 1 || p.autoGen != 1 {
		t.Fatalf("解析结果不对: %+v", p)
	}
	var compat struct {
		Mode   string            `json:"mode"`
		Fields map[string]string `json:"fields"`
	}
	if err := json.Unmarshal([]byte(p.compatJSON), &compat); err != nil {
		t.Fatal(err)
	}
	if compat.Mode != "ensure" || compat.Fields["thinking"] != "drop" {
		t.Fatalf("compat 解析不对: %+v", compat)
	}
}

func TestParseCreateKeyPrefsRejectsBadValues(t *testing.T) {
	if _, msg := parseCreateKeyPrefs(map[string]any{"quota_limit": -1}); msg == "" {
		t.Fatal("负的消费封顶必须拒绝")
	}
	if _, msg := parseCreateKeyPrefs(map[string]any{
		"compat": map[string]any{"mode": "yolo"},
	}); msg == "" {
		t.Fatal("非法兼容模式必须拒绝")
	}
	if _, msg := parseCreateKeyPrefs(map[string]any{
		"compat": map[string]any{"fields": map[string]any{"thinking": "nope"}},
	}); msg == "" {
		t.Fatal("非法字段策略必须拒绝")
	}
}

func TestParseQuotaLimit(t *testing.T) {
	if _, ok := parseQuotaLimit(-0.01); ok {
		t.Fatal("负数必须非法")
	}
	if v, ok := parseQuotaLimit("8.8"); !ok || v != 8.8 {
		t.Fatalf("数字字符串应可解析，得到 %v %v", v, ok)
	}
}

func TestKeyAutoGenSessionID(t *testing.T) {
	cases := []struct {
		name string
		body map[string]any
		want int
	}{
		{"缺省", map[string]any{}, 0},
		{"数字 1", map[string]any{"auto_gen_session_id": 1}, 1},
		{"字符串 1", map[string]any{"auto_gen_session_id": "1"}, 1},
		{"数字 0", map[string]any{"auto_gen_session_id": 0}, 0},
		{"非法 2", map[string]any{"auto_gen_session_id": 2}, 0},
		{"负数", map[string]any{"auto_gen_session_id": -1}, 0},
		{"布尔 true", map[string]any{"auto_gen_session_id": true}, 0},
		{"字符串 abc", map[string]any{"auto_gen_session_id": "abc"}, 0},
		{"null", map[string]any{"auto_gen_session_id": nil}, 0},
	}
	for _, tc := range cases {
		if got := keyAutoGenSessionID(tc.body); got != tc.want {
			t.Fatalf("%s: got %d want %d", tc.name, got, tc.want)
		}
	}
}
