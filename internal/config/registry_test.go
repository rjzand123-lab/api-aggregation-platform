// 配置注册表测试：默认值、越界/非法回退与类型校验。
package config

import (
	"strings"
	"testing"
)

// TestSpecsCoverage 至少 8 个真实键且字段完整
func TestSpecsCoverage(t *testing.T) {
	all := AllSpecs()
	if len(all) < 8 {
		t.Fatalf("注册表键数量不足：%d", len(all))
	}
	seen := map[string]bool{}
	for _, s := range all {
		if s.Key == "" || s.Kind == "" || s.Desc == "" {
			t.Fatalf("规格字段缺失：%+v", s)
		}
		if seen[s.Key] {
			t.Fatalf("重复键：%s", s.Key)
		}
		seen[s.Key] = true
		if _, ok := SpecOf(s.Key); !ok {
			t.Fatalf("SpecOf 查不到：%s", s.Key)
		}
	}
	if _, ok := SpecOf("no_such_key_xyz"); ok {
		t.Fatal("未注册键不应命中")
	}
}

// TestParseSpecInt 默认值、合法值与越界/非法回退
func TestParseSpecInt(t *testing.T) {
	spec, ok := SpecOf("failover_max_sources")
	if !ok {
		t.Fatal("缺少 failover_max_sources")
	}
	if n, ok := ParseSpecInt(spec, ""); n != 3 || ok {
		t.Fatalf("空值应回退默认：n=%d ok=%v", n, ok)
	}
	if n, ok := ParseSpecInt(spec, "5"); n != 5 || !ok {
		t.Fatalf("合法值解析错误：n=%d ok=%v", n, ok)
	}
	if n, ok := ParseSpecInt(spec, " 8 "); n != 8 || !ok {
		t.Fatalf("带空格合法值解析错误：n=%d ok=%v", n, ok)
	}
	if n, ok := ParseSpecInt(spec, "0"); n != 3 || ok {
		t.Fatalf("下越界应回退默认：n=%d ok=%v", n, ok)
	}
	if n, ok := ParseSpecInt(spec, "9"); n != 3 || ok {
		t.Fatalf("上越界应回退默认：n=%d ok=%v", n, ok)
	}
	if n, ok := ParseSpecInt(spec, "abc"); n != 3 || ok {
		t.Fatalf("非法值应回退默认：n=%d ok=%v", n, ok)
	}
}

// TestValidateSpecValue 类型与范围校验
func TestValidateSpecValue(t *testing.T) {
	spec, _ := SpecOf("log_retain_days")
	if err := ValidateSpecValue(spec, "30"); err != nil {
		t.Fatalf("合法整数被拒：%v", err)
	}
	if err := ValidateSpecValue(spec, "0"); err == nil {
		t.Fatal("越界整数应报错")
	}
	if err := ValidateSpecValue(spec, "x"); err == nil {
		t.Fatal("非整数应报错")
	}
	bspec, ok := SpecOf("route_cooldown_enabled")
	if !ok || bspec.Kind != "bool" {
		t.Fatalf("缺少布尔键规格：%+v", bspec)
	}
	for _, v := range []string{"0", "1", "true", "false", "on", "off"} {
		if err := ValidateSpecValue(bspec, v); err != nil {
			t.Fatalf("布尔值 %q 被拒：%v", v, err)
		}
	}
	if err := ValidateSpecValue(bspec, "maybe"); err == nil {
		t.Fatal("非法布尔值应报错")
	}
}

// TestTimeoutSpecs 分层超时键的默认值与合法范围。
func TestTimeoutSpecs(t *testing.T) {
	cases := []struct {
		key     string
		def     int
		okVal   string
		badLow  string
		badHigh string
	}{
		{"timeout.connect", 10, "30", "0", "301"},
		{"timeout.first_byte", 60, "120", "0", "3601"},
		{"timeout.stream_idle", 60, "90", "0", "3601"},
		{"timeout.total", 600, "900", "0", "86401"},
	}
	for _, c := range cases {
		spec, ok := SpecOf(c.key)
		if !ok {
			t.Fatalf("缺少超时配置键 %s", c.key)
		}
		if spec.Kind != "int" || spec.Desc == "" {
			t.Fatalf("%s 规格不完整：%+v", c.key, spec)
		}
		if n, ok := ParseSpecInt(spec, ""); n != c.def || ok {
			t.Fatalf("%s 空值应回退默认 %d，实际 n=%d ok=%v", c.key, c.def, n, ok)
		}
		if n, ok := ParseSpecInt(spec, c.okVal); !ok || n == c.def {
			t.Fatalf("%s 合法值 %s 解析错误：n=%d ok=%v", c.key, c.okVal, n, ok)
		}
		for _, bad := range []string{c.badLow, c.badHigh} {
			if n, ok := ParseSpecInt(spec, bad); n != c.def || ok {
				t.Fatalf("%s 越界值 %s 应回退默认 %d：n=%d ok=%v", c.key, bad, c.def, n, ok)
			}
			if err := ValidateSpecValue(spec, bad); err == nil {
				t.Fatalf("%s 越界值 %s 应校验失败", c.key, bad)
			}
		}
	}
}

// TestDefaultsMatchCode 核对关键默认值与现有代码常量一致
func TestDefaultsMatchCode(t *testing.T) {
	cases := map[string]string{
		"log_retain_days":             "7",
		"balance_log_retain_days":     "15",
		"pay_order_retain_days":       "30",
		"moderation_retain_days":      "15",
		"ctx_gate_paid_tokens":        "512000",
		"key_cooldown_sec":            "60",
		"quota_cooldown_sec":          "86400",
		"credit_cooldown_sec":         "86400",
		"session_idle_timeout":        "120",
		"route_cooldown_enabled":      "1",
		"quota_cooldown_follow_reset": "0",
	}
	for key, want := range cases {
		spec, ok := SpecOf(key)
		if !ok {
			t.Fatalf("缺少键 %s", key)
		}
		if spec.Default != want {
			t.Fatalf("%s 默认值=%s，期望 %s", key, spec.Default, want)
		}
	}
	if !strings.HasPrefix(APIVersion, "v") {
		t.Fatalf("APIVersion 格式异常：%q", APIVersion)
	}
}
