// 阶段 8 T8.9：错误原因归一化纯函数测试（不依赖 DB）。
package app

import "testing"

// TestNormalizeErrorReasonCategories 各分类命中与成功返回空串。
func TestNormalizeErrorReasonCategories(t *testing.T) {
	cases := []struct {
		msg    string
		status int
		source string
		want   string
	}{
		{"", 200, "", ""},
		{"", 0, "", ""},
		{"upstream request timeout", 0, ErrSourceNetwork, ErrReasonUpstreamTimeout},
		{"deadline exceeded", 504, ErrSourceUpstream, ErrReasonUpstreamTimeout},
		{"Too Many Requests", 429, ErrSourceUpstream, ErrReasonUpstreamRateLimit},
		{"额度耗尽", 200, ErrSourceUpstream, ErrReasonUpstreamRateLimit},
		{"Unauthorized: invalid api key", 401, ErrSourceUpstream, ErrReasonUpstreamAuth},
		{"model_not_found", 404, ErrSourceUpstream, ErrReasonUpstreamModelMissing},
		{"unknown model xyz", 400, ErrSourceUpstream, ErrReasonUpstreamModelMissing},
		{"context canceled", 0, ErrSourceNetwork, ErrReasonClientCancel},
		{"客户端断开连接", 0, ErrSourceNetwork, ErrReasonClientCancel},
		{"内容安全检测拦截（未发送上游）", 451, ErrSourcePlatform, ErrReasonLocalBlock},
		{"模型权限不足", 403, ErrSourcePlatform, ErrReasonLocalBlock},
		{"模型 \"x\" 没有可用的 API 源", 503, ErrSourcePlatform, ErrReasonNoSource},
		{"上游 2xx 但整条流零内容（空流）", 502, ErrSourceUpstream, ErrReasonEmpty},
		{"upstream 500 internal error", 500, ErrSourceUpstream, ErrReasonUpstreamError},
	}
	for _, c := range cases {
		if got := NormalizeErrorReason(c.msg, c.status, c.source); got != c.want {
			t.Errorf("NormalizeErrorReason(%q,%d,%q)=%q，期望 %q", c.msg, c.status, c.source, got, c.want)
		}
	}
}

// TestNormalizeErrorReasonClientCancelPrecedence 客户端取消优先于其他分类（即使状态码 499/超时文案）。
func TestNormalizeErrorReasonClientCancelPrecedence(t *testing.T) {
	if got := NormalizeErrorReason("timeout while reading: client disconnected", 499, ErrSourceNetwork); got != ErrReasonClientCancel {
		t.Fatalf("客户端断开应优先归为 client_cancel，实际 %q", got)
	}
}

// TestNormalizeErrorReasonNoSourceNotSwallowedByLocal 无源优先于 local_block 兜底。
func TestNormalizeErrorReasonNoSourceNotSwallowedByLocal(t *testing.T) {
	if got := NormalizeErrorReason("没有可用的 API 源", 503, ErrSourcePlatform); got != ErrReasonNoSource {
		t.Fatalf("无源应归为 no_source，实际 %q", got)
	}
}
