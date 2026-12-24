// 协议错误形状的 handler 级回归：panic 兜底、未知 /v1 路由、计数接口与内容拦截
// 都按入站路径输出对应形状（/v1/messages → Anthropic，其余 /v1 → OpenAI，非 /v1 → 平台）。
package httpsrv

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"aiapigo/internal/app"
)

// assertErrorShape 断言响应体符合指定协议的错误形状
func assertErrorShape(t *testing.T, body []byte, shape string, status int) {
	t.Helper()
	switch shape {
	case errorShapeAnthropic:
		var env struct {
			Type  string `json:"type"`
			Error struct {
				Type    string `json:"type"`
				Message string `json:"message"`
			} `json:"error"`
		}
		if err := json.Unmarshal(body, &env); err != nil {
			t.Fatalf("Anthropic 响应不是合法 JSON: %v, body=%s", err, body)
		}
		if env.Type != "error" || env.Error.Type == "" || env.Error.Message == "" {
			t.Fatalf("必须是 Anthropic 错误形状（含 type=error）: %s", body)
		}
	case errorShapeOpenAI:
		var env struct {
			Error struct {
				Message string `json:"message"`
				Type    string `json:"type"`
				Code    string `json:"code"`
			} `json:"error"`
		}
		if err := json.Unmarshal(body, &env); err != nil {
			t.Fatalf("OpenAI 响应不是合法 JSON: %v, body=%s", err, body)
		}
		if env.Error.Message == "" || env.Error.Type == "" || env.Error.Code != strconv.Itoa(status) {
			t.Fatalf("必须是 OpenAI 错误形状（code=%d）: %s", status, body)
		}
	default:
		var env struct {
			OK    bool   `json:"ok"`
			Error string `json:"error"`
		}
		if err := json.Unmarshal(body, &env); err != nil {
			t.Fatalf("平台响应不是合法 JSON: %v, body=%s", err, body)
		}
		if env.OK || env.Error == "" {
			t.Fatalf("必须是平台形状 {ok:false,error}: %s", body)
		}
	}
}

// recoverPanic 按入站路径输出对应协议形状的 500
func TestRecoverPanicProtocolShapes(t *testing.T) {
	h := recoverPanic(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		panic("boom")
	}))
	cases := []struct {
		path  string
		shape string
	}{
		{"/v1/messages", errorShapeAnthropic},
		{"/v1/chat/completions", errorShapeOpenAI},
		{"/api/admin", errorShapePlatform},
	}
	for _, c := range cases {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, c.path, nil))
		if rec.Code != http.StatusInternalServerError {
			t.Fatalf("%s 状态码 = %d, want 500", c.path, rec.Code)
		}
		assertErrorShape(t, rec.Body.Bytes(), c.shape, http.StatusInternalServerError)
	}
}

// testAuthServer 用空壳 App 的 L1 鉴权缓存跳过真实 DB/Redis（配置指向不可达端口）
func testAuthServer(t *testing.T) *Server {
	t.Helper()
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "common"), 0o755); err != nil {
		t.Fatal(err)
	}
	cfg := `{"db":{"host":"127.0.0.1","port":1,"name":"parity_test"},` +
		`"redis":{"host":"127.0.0.1","port":1,"prefix":"parity_test:"}}`
	if err := os.WriteFile(filepath.Join(root, "common", "config.json"), []byte(cfg), 0o600); err != nil {
		t.Fatal(err)
	}
	a, err := app.New(root)
	if err != nil || a == nil {
		t.Fatalf("app.New: %v", err)
	}
	// 超级密钥（无绑定用户）只走 L1，不会触发 Redis/DB。
	a.L1Set("auth:"+app.HashKey("parity-test-key"), map[string]any{"id": 1, "enabled": 1, "key_type": 5}, time.Minute)
	return &Server{App: a}
}

// 未知 /v1 路由 404 按路径定形状；/v1/messages 非法 JSON 走统一流水线前置校验
func TestV1RouteErrorShapes(t *testing.T) {
	s := testAuthServer(t)
	post := func(path, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
		req.Header.Set("x-api-key", "parity-test-key")
		rec := httptest.NewRecorder()
		s.handleV1(rec, req)
		return rec
	}

	if rec := post("/v1/messages/unknown", "{}"); rec.Code != http.StatusNotFound {
		t.Fatalf("未知 /v1/messages 子路由状态码 = %d, want 404", rec.Code)
	} else {
		assertErrorShape(t, rec.Body.Bytes(), errorShapeAnthropic, http.StatusNotFound)
	}
	if rec := post("/v1/unknown", "{}"); rec.Code != http.StatusNotFound {
		t.Fatalf("未知 /v1 路由状态码 = %d, want 404", rec.Code)
	} else {
		assertErrorShape(t, rec.Body.Bytes(), errorShapeOpenAI, http.StatusNotFound)
	}

	if rec := post("/v1/messages", "{bad"); rec.Code != http.StatusBadRequest {
		t.Fatalf("/v1/messages 非法 JSON 状态码 = %d, want 400", rec.Code)
	} else {
		assertErrorShape(t, rec.Body.Bytes(), errorShapeAnthropic, http.StatusBadRequest)
	}
	if rec := post("/v1/messages/count_tokens", "{bad"); rec.Code != http.StatusBadRequest {
		t.Fatalf("count_tokens 非法 JSON 状态码 = %d, want 400", rec.Code)
	} else {
		assertErrorShape(t, rec.Body.Bytes(), errorShapeAnthropic, http.StatusBadRequest)
	}
	// 合法 count_tokens 请求离线可用：本地估算，不碰 DB/上游
	rec := post("/v1/messages/count_tokens", `{"model":"claude","messages":[{"role":"user","content":"hi"}]}`)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "input_tokens") {
		t.Fatalf("count_tokens 合法请求应返回 200 + input_tokens: %d %s", rec.Code, rec.Body.String())
	}
}

// 内容拦截在 /v1/messages 下输出 Anthropic 形状（与熔断分支共用 writeBlock）
func TestModerationBlockAnthropicShape(t *testing.T) {
	s, _ := gateServer(t)
	req := httptest.NewRequest(http.MethodPost, "/v1/messages", strings.NewReader("{}"))
	rec := httptest.NewRecorder()
	if !s.moderationCheck(rec, req, jailbreakBody(), map[string]any{"id": 1}, nil, 1, "sess") {
		t.Fatal("越狱请求必须被拦截")
	}
	if rec.Code != http.StatusUnavailableForLegalReasons {
		t.Fatalf("状态码 = %d, want 451", rec.Code)
	}
	assertErrorShape(t, rec.Body.Bytes(), errorShapeAnthropic, http.StatusUnavailableForLegalReasons)
}
