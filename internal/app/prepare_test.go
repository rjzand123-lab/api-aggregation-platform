package app

import (
	"testing"
)

const phpPrepareBoot = `require '/www/wwwroot/aiapi.yiqit.top/common/bootstrap.php'; require_once '/www/wwwroot/aiapi.yiqit.top/common/router.php'; require_once '/www/wwwroot/aiapi.yiqit.top/common/proxy.php'; require_once '/www/wwwroot/aiapi.yiqit.top/v1/request-prep.php'; `

// phpNormalizeTools 用 PHP 的 normalize_tools 作为 oracle

func TestReasoningEffortAlias(t *testing.T) {
	// PHP 的行为：命中白名单的值原样保留（不 trim 不转小写），
	// 只有不在白名单时才查别名表；表外值删除。
	cases := map[string]string{
		"low": "low", "medium": "medium", "high": "high", "xhigh": "xhigh", "none": "none",
		"max": "xhigh", "maximum": "xhigh", "absolute": "xhigh",
		"min": "low", "minimum": "low", "off": "none",
		"MAX": "xhigh", "OFF": "none",
		"LOW": "LOW", "  high  ": "  high  ",
	}
	for in, want := range cases {
		body := map[string]any{"reasoning_effort": in}
		NormalizeReasoningEffort(body)
		got, _ := body["reasoning_effort"].(string)
		if got != want {
			t.Errorf("effort %q → %q, want %q", in, got, want)
		}
	}
	// 表外值必须删除
	body := map[string]any{"reasoning_effort": "ultra"}
	NormalizeReasoningEffort(body)
	if _, ok := body["reasoning_effort"]; ok {
		t.Error("unknown effort should be removed")
	}
}

// TestCapMaxOutputTokens 三种字段名都要截断
func TestCapMaxOutputTokens(t *testing.T) {
	body := map[string]any{
		"max_tokens":            100000,
		"max_completion_tokens": 128000,
		"max_output_tokens":     70000,
	}
	CapMaxOutputTokens(body)
	for _, f := range []string{"max_tokens", "max_completion_tokens", "max_output_tokens"} {
		if n, _ := toIntStrict(body[f]); n != 65536 {
			t.Errorf("%s = %v, want 65536", f, body[f])
		}
	}
	// 小于上限不动
	body2 := map[string]any{"max_tokens": 1000}
	CapMaxOutputTokens(body2)
	if n, _ := toIntStrict(body2["max_tokens"]); n != 1000 {
		t.Errorf("small value changed: %v", body2["max_tokens"])
	}
}
