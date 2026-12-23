package app

import "testing"

// TestValidateSamplingParamsRejects 越界与非数字必须拒
//
// 这条是审查 2.4 的回归：改前 temperature=-1 / top_p=1.5 / "0.5" / [0.5]
// 全部原样透传给上游，只有上游才报错。
func TestValidateSamplingParamsRejects(t *testing.T) {
	cases := []struct {
		name string
		body map[string]any
	}{
		{"temperature 负数", map[string]any{"temperature": -0.1}},
		{"temperature 超上界", map[string]any{"temperature": 2.1}},
		{"temperature 超大值", map[string]any{"temperature": 1e18}},
		{"top_p 负数", map[string]any{"top_p": -1.0}},
		{"top_p 超上界", map[string]any{"top_p": 1.5}},
		{"temperature 字符串", map[string]any{"temperature": "0.5"}},
		{"temperature 数组", map[string]any{"temperature": []any{0.5}}},
		{"top_p 对象", map[string]any{"top_p": map[string]any{"v": 0.5}}},
		{"top_p 布尔", map[string]any{"top_p": true}},
	}
	for _, c := range cases {
		if msg := ValidateSamplingParams(c.body); msg == "" {
			t.Fatalf("%s 应被拒，实际通过", c.name)
		}
	}
}

// TestValidateSamplingParamsAccepts 边界值与缺省必须放行
//
// 边界包含 0 与上界本身：0 是合法取值（temperature=0 表示确定性输出），
// 不能与「未指定」混为一谈，也不能被误拒。
func TestValidateSamplingParamsAccepts(t *testing.T) {
	cases := []struct {
		name string
		body map[string]any
	}{
		{"空体", map[string]any{}},
		{"nil 值", map[string]any{"temperature": nil, "top_p": nil}},
		{"下界 0", map[string]any{"temperature": 0.0, "top_p": 0.0}},
		{"temperature 上界", map[string]any{"temperature": 2.0}},
		{"top_p 上界", map[string]any{"top_p": 1.0}},
		{"常用值", map[string]any{"temperature": 0.7, "top_p": 0.9}},
		{"整型写法", map[string]any{"temperature": 1, "top_p": 0}},
	}
	for _, c := range cases {
		if msg := ValidateSamplingParams(c.body); msg != "" {
			t.Fatalf("%s 应通过，实际被拒：%s", c.name, msg)
		}
	}
}

// TestValidateSamplingParamsNilBody nil 请求体不 panic
func TestValidateSamplingParamsNilBody(t *testing.T) {
	if msg := ValidateSamplingParams(nil); msg != "" {
		t.Fatalf("nil body 应通过，实际：%s", msg)
	}
}
