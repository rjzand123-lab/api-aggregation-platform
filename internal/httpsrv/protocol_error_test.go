// 协议错误形状测试：/v1/messages 的 413 必须是 Anthropic 形状，其余路径不回归。
package httpsrv

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// errorShapeForPath 的协议识别与大小写/前缀边界
func TestErrorShapeForPath(t *testing.T) {
	cases := []struct {
		path string
		want string
	}{
		{"/v1/messages", errorShapeAnthropic},
		{"/v1/messages/", errorShapeAnthropic},
		{"/v1/messages/count_tokens", errorShapeAnthropic},
		{"/V1/Messages", errorShapeAnthropic},
		{"/v1/messagesX", errorShapeOpenAI},
		{"/v1/messagesX/foo", errorShapeOpenAI},
		{"/v1/chat/completions", errorShapeOpenAI},
		{"/v1/responses", errorShapeOpenAI},
		{"/v1/models", errorShapeOpenAI},
		{"/v1", errorShapeOpenAI},
		{"/v1/", errorShapeOpenAI},
		{"/v1foo", errorShapePlatform},
		{"/v2/messages", errorShapePlatform},
		{"/api/admin", errorShapePlatform},
		{"/api/user", errorShapePlatform},
		{"/", errorShapePlatform},
		{"", errorShapePlatform},
	}
	for _, c := range cases {
		if got := errorShapeForPath(c.path); got != c.want {
			t.Errorf("errorShapeForPath(%q) = %q, want %q", c.path, got, c.want)
		}
	}
}

// runBodyLimit413 让 bodyLimit 判定超限并返回响应记录器与下游是否被调用
func runBodyLimit413(path string) (*httptest.ResponseRecorder, bool) {
	called := false
	h := bodyLimit(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		called = true
		w.WriteHeader(http.StatusOK)
	}))
	r := httptest.NewRequest(http.MethodPost, path, strings.NewReader("{}"))
	r.ContentLength = maxBodyDefault + 1
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, r)
	return rec, called
}

// /v1/messages 超限：413 + Anthropic 形状（顶层 type=error，error.type/message 非空）
func Test413AnthropicShape(t *testing.T) {
	for _, path := range []string{"/v1/messages", "/v1/messages/", "/v1/messages/count_tokens"} {
		rec, called := runBodyLimit413(path)
		if called {
			t.Fatalf("%s 超限时不应进入下游 handler", path)
		}
		if rec.Code != http.StatusRequestEntityTooLarge {
			t.Fatalf("%s 状态码 = %d, want 413", path, rec.Code)
		}
		var env struct {
			Type  string `json:"type"`
			Error struct {
				Type    string `json:"type"`
				Message string `json:"message"`
			} `json:"error"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
			t.Fatalf("%s 响应不是合法 JSON: %v, body=%s", path, err, rec.Body.String())
		}
		if env.Type != "error" || env.Error.Type == "" || env.Error.Message == "" {
			t.Fatalf("%s 必须是 Anthropic 错误形状: %s", path, rec.Body.String())
		}
		if env.Error.Type != "request_too_large" {
			t.Fatalf("%s error.type = %q, want request_too_large", path, env.Error.Type)
		}
	}
}

// 其余路径 413 形状不变：OpenAI 路径仍是 error 信封，非 /v1 仍是 {ok:false,error}
func Test413OtherShapesUnchanged(t *testing.T) {
	rec, called := runBodyLimit413("/v1/chat/completions")
	if called || rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("chat 413 状态码 = %d, called=%v", rec.Code, called)
	}
	var oa struct {
		Error struct {
			Message string `json:"message"`
			Type    string `json:"type"`
			Code    string `json:"code"`
		} `json:"error"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &oa); err != nil {
		t.Fatalf("OpenAI 413 不是合法 JSON: %v", err)
	}
	if oa.Error.Message != "请求体过大" || oa.Error.Type != "request_too_large" || oa.Error.Code != "413" {
		t.Fatalf("OpenAI 413 字段变了: %s", rec.Body.String())
	}

	// /v1/messagesX 不是 Anthropic 路由，仍按 OpenAI 形状输出
	rec, _ = runBodyLimit413("/v1/messagesX")
	if !strings.Contains(rec.Body.String(), `"error":{`) {
		t.Fatalf("/v1/messagesX 应保持 OpenAI 形状: %s", rec.Body.String())
	}

	// 非 /v1 路径保持平台形状
	rec, _ = runBodyLimit413("/api/admin?route=sources")
	if rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("admin 413 状态码 = %d", rec.Code)
	}
	var pf struct {
		OK    bool   `json:"ok"`
		Error string `json:"error"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &pf); err != nil {
		t.Fatalf("平台 413 不是合法 JSON: %v, body=%s", err, rec.Body.String())
	}
	if pf.OK || pf.Error != "请求体过大" {
		t.Fatalf("平台 413 形状变了: %s", rec.Body.String())
	}
}

// writeProtocolError：空文案、非法 type、空 code 都要有兜底，不能输出空错误
func TestWriteProtocolErrorDefaults(t *testing.T) {
	rec := httptest.NewRecorder()
	writeProtocolError(rec, httptest.NewRequest(http.MethodPost, "/v1/messages", nil),
		http.StatusInternalServerError, "", "", "  ")
	var an struct {
		Type  string `json:"type"`
		Error struct {
			Type    string `json:"type"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &an); err != nil {
		t.Fatalf("非法 JSON: %v, body=%s", err, rec.Body.String())
	}
	if an.Type != "error" || an.Error.Type != errorTypeForStatus(500) || an.Error.Message != defaultErrorMessage {
		t.Fatalf("Anthropic 兜底不对: %s", rec.Body.String())
	}

	rec = httptest.NewRecorder()
	writeProtocolError(rec, httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil),
		http.StatusRequestEntityTooLarge, "bad type!", "", "")
	var oa struct {
		Error struct {
			Message string `json:"message"`
			Type    string `json:"type"`
			Code    string `json:"code"`
		} `json:"error"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &oa); err != nil {
		t.Fatalf("非法 JSON: %v", err)
	}
	if oa.Error.Type != "request_too_large" || oa.Error.Code != "413" || oa.Error.Message != defaultErrorMessage {
		t.Fatalf("OpenAI 兜底不对: %s", rec.Body.String())
	}

	rec = httptest.NewRecorder()
	writeProtocolError(rec, httptest.NewRequest(http.MethodPost, "/api/admin", nil),
		http.StatusBadRequest, "", "", "")
	var pf struct {
		OK    bool   `json:"ok"`
		Error string `json:"error"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &pf); err != nil {
		t.Fatalf("非法 JSON: %v", err)
	}
	if pf.OK || pf.Error != defaultErrorMessage {
		t.Fatalf("平台兜底不对: %s", rec.Body.String())
	}
}

// 长/超长非法 type 不能原样回显
func TestNormalizeErrorTypeRejectsBadToken(t *testing.T) {
	long := strings.Repeat("a", 65)
	if got := normalizeErrorType(long, 400); got != errorTypeForStatus(400) {
		t.Fatalf("超长 type 应回退派生值，got %q", got)
	}
	if got := normalizeErrorType("x\"y", 400); got != errorTypeForStatus(400) {
		t.Fatalf("含引号 type 应回退派生值，got %q", got)
	}
	if got := normalizeErrorType("upstream_error", 502); got != "upstream_error" {
		t.Fatalf("合法 type 应保留，got %q", got)
	}
}
