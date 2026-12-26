// 阶段 7 T7.5/T7.6/T7.18：/v1 访问控制（IP 白/黑名单、模型/源权限）的 handler 级测试。
//
// 三个断言维度：越权模型/源 → 403 且零上游调用零扣费；非白名单/黑名单 → 403；
// 伪造 X-Forwarded-For 不可信（真实 IP 只认 ResolveIPInfo.Final）。
// 用空壳 App + L1 鉴权缓存（同 pipeline_error_shape_test.go），不依赖 DB/Redis/上游。
package httpsrv

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"aiapigo/internal/app"
)

// accessTestServer 构造一个带访问控制字段的测试服务（L1 鉴权缓存注入密钥行）
func accessTestServer(t *testing.T, keyRow map[string]any) *Server {
	t.Helper()
	s := testAuthServer(t)
	a := s.App
	row := map[string]any{"id": 42, "enabled": 1, "key_type": 5, "key_tiers": 15}
	for k, v := range keyRow {
		row[k] = v
	}
	a.L1Set("auth:"+app.HashKey("access-test-key"), row, time.Minute)
	return s
}

// accessV1Post 构造带密钥头的 /v1 POST 请求并执行 handleV1
func accessV1Post(s *Server, path, body string, header map[string]string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
	req.RemoteAddr = "127.0.0.1:12345"
	req.Header.Set("x-api-key", "access-test-key")
	for k, v := range header {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	s.handleV1(rec, req)
	return rec
}

// errorTypeOf 解出 OpenAI 形状的 error.type（用于断言 403 的原因码）
func errorTypeOf(t *testing.T, body []byte) string {
	t.Helper()
	var env struct {
		Error struct {
			Type    string `json:"type"`
			Message string `json:"message"`
			Code    string `json:"code"`
		} `json:"error"`
	}
	if err := json.Unmarshal(body, &env); err != nil {
		t.Fatalf("响应不是合法 JSON: %v, body=%s", err, body)
	}
	return env.Error.Type
}

// 黑名单命中：在路由分发前就 403，且 /v1/models 这类本地路由也不放行
func TestV1AccessIPBlacklistDeniesBeforeDispatch(t *testing.T) {
	s := accessTestServer(t, map[string]any{"ip_blacklist": "127.0.0.1"})
	rec := accessV1Post(s, "/v1/models", "", nil)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("黑名单应 403，got %d body=%s", rec.Code, rec.Body.String())
	}
	if got := errorTypeOf(t, rec.Body.Bytes()); got != app.KeyAccessIPBlocked {
		t.Fatalf("error.type = %q, want %q", got, app.KeyAccessIPBlocked)
	}
}

// 白名单不含当前 IP：403 ip_not_allowed
func TestV1AccessIPWhitelistDenies(t *testing.T) {
	s := accessTestServer(t, map[string]any{"ip_whitelist": "10.0.0.0/8"})
	rec := accessV1Post(s, "/v1/models", "", nil)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("非白名单应 403，got %d body=%s", rec.Code, rec.Body.String())
	}
	if got := errorTypeOf(t, rec.Body.Bytes()); got != app.KeyAccessIPNotAllowed {
		t.Fatalf("error.type = %q, want %q", got, app.KeyAccessIPNotAllowed)
	}
}

// 白名单命中（127.0.0.1 在 127.0.0.0/8 内）：放行到列表接口（本地应答 200）
func TestV1AccessIPWhitelistAllows(t *testing.T) {
	s := accessTestServer(t, map[string]any{
		"ip_whitelist": "127.0.0.0/8",
		"ip_blacklist": "10.0.0.1",
	})
	rec := accessV1Post(s, "/v1/models", "", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("白名单命中应放行，got %d body=%s", rec.Code, rec.Body.String())
	}
}

// 伪造 X-Forwarded-For 不可信：来源不是受信代理时，只能看直连地址。
//
// 直连 127.0.0.1（回环，nginx 同机反代）→ 这里 ResolveClientIP 的规则是
// 「回环只认 X-Real-IP，绝不读 XFF」。所以攻击者带的 XFF 必须被忽略，
// 判定仍按 X-Real-IP / 直连地址走白名单。
func TestV1AccessForgedForwardedForIgnored(t *testing.T) {
	s := accessTestServer(t, map[string]any{"ip_whitelist": "203.0.113.9"})
	// 伪造头声称自己来自白名单地址，但来源不可信（直连回环 + 无 X-Real-IP）
	rec := accessV1Post(s, "/v1/models", "", map[string]string{
		"X-Forwarded-For":  "203.0.113.9",
		"CF-Connecting-IP": "203.0.113.9",
	})
	if rec.Code != http.StatusForbidden {
		t.Fatalf("伪造 XFF 不应绕过白名单，got %d body=%s", rec.Code, rec.Body.String())
	}
	if got := errorTypeOf(t, rec.Body.Bytes()); got != app.KeyAccessIPNotAllowed {
		t.Fatalf("error.type = %q, want %q", got, app.KeyAccessIPNotAllowed)
	}
}

// 模型越权：403 model_forbidden，且在选源/上游之前结束（不建占位日志）
func TestV1AccessModelForbiddenZeroUpstream(t *testing.T) {
	s := accessTestServer(t, map[string]any{"allowed_models": "gpt-4o"})
	rec := accessV1Post(s, "/v1/chat/completions",
		`{"model":"gpt-4o-mini","messages":[{"role":"user","content":"hi"}]}`, nil)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("模型越权应 403，got %d body=%s", rec.Code, rec.Body.String())
	}
	if got := errorTypeOf(t, rec.Body.Bytes()); got != app.KeyAccessModelForbidden {
		t.Fatalf("error.type = %q, want %q", got, app.KeyAccessModelForbidden)
	}
	// 零上游调用：测试环境没有任何可用源，若放行会得到 503/402 之类；
	// 这里必须是 403 且在选源前就返回。
	if strings.Contains(rec.Body.String(), "no_source_available") {
		t.Fatalf("模型越权不应走到选源：%s", rec.Body.String())
	}
}

// 模型权限放行：gpt-4o 在 allowed_models 内 → 不因模型权限 403
func TestV1AccessModelAllowedPassesModelGate(t *testing.T) {
	s := accessTestServer(t, map[string]any{"allowed_models": `["gpt-4o"]`})
	rec := accessV1Post(s, "/v1/chat/completions",
		`{"model":"gpt-4o","messages":[{"role":"user","content":"hi"}]}`, nil)
	if rec.Code == http.StatusForbidden && errorTypeOf(t, rec.Body.Bytes()) == app.KeyAccessModelForbidden {
		t.Fatalf("模型在内应通过模型权限门：%s", rec.Body.String())
	}
}

// /v1/messages 越权模型：Anthropic 形状的 403
func TestV1AccessModelForbiddenAnthropicShape(t *testing.T) {
	s := accessTestServer(t, map[string]any{"allowed_models": "gpt-4o"})
	rec := accessV1Post(s, "/v1/messages",
		`{"model":"claude-3-5-sonnet","max_tokens":16,"messages":[{"role":"user","content":"hi"}]}`, nil)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("越权模型应 403，got %d body=%s", rec.Code, rec.Body.String())
	}
	assertErrorShape(t, rec.Body.Bytes(), errorShapeAnthropic, http.StatusForbidden)
}

// 源权限：allowed_sources 不含当前源 → 403 source_forbidden（在选源之后、转发之前）
func TestV1AccessSourceForbidden(t *testing.T) {
	s := accessTestServer(t, map[string]any{"allowed_sources": "999"})
	// 直接调判定层（handler 级需要真实源行）：与 v1AccessSourceDeny 同口径
	c := s.App.AuthBearer("access-test-key")
	if c == nil {
		t.Fatal("测试密钥必须能鉴权通过")
	}
	if r := app.KeyAccessSource(c.Key, 1); r != app.KeyAccessSourceForbidden {
		t.Fatalf("源 1 不在 allowed_sources 应拒绝，got %q", r)
	}
	if r := app.KeyAccessSource(c.Key, 999); r != "" {
		t.Fatalf("源 999 在 allowed_sources 应放行，got %q", r)
	}
	rec := httptest.NewRecorder()
	if !s.v1AccessSourceDeny(rec, httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil), c, map[string]any{"id": 1}, false) {
		t.Fatal("源越权必须写拒绝响应")
	}
	if rec.Code != http.StatusForbidden {
		t.Fatalf("源越权应 403，got %d", rec.Code)
	}
	if got := errorTypeOf(t, rec.Body.Bytes()); got != app.KeyAccessSourceForbidden {
		t.Fatalf("error.type = %q, want %q", got, app.KeyAccessSourceForbidden)
	}
}

// 哨兵模型（本地应答，不含真实模型）不被 allowed_models 拦下
func TestV1AccessSentinelModelSkipsGate(t *testing.T) {
	s := accessTestServer(t, map[string]any{"allowed_models": "gpt-4o"})
	c := s.App.AuthBearer("access-test-key")
	rec := httptest.NewRecorder()
	if s.v1AccessModelDeny(rec, httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil), c, "SENTINEL:/v1/models", false) {
		t.Fatal("哨兵模型不应被模型权限拦截")
	}
	if rec.Code != 200 {
		t.Fatalf("哨兵模型放行不应写响应，got %d", rec.Code)
	}
}

// 解析：6 个字段的规范化与非法值
func TestParseKeyAccessLimits(t *testing.T) {
	v, ok := parseKeyAccessLimits(map[string]any{
		"ip_whitelist":    "10.0.0.1\n 10.0.0.2 ,10.0.0.1",
		"ip_blacklist":    `["8.8.8.8"]`,
		"allowed_models":  "gpt-4o, gpt-4o",
		"allowed_sources": "3\n7",
		"max_concurrent":  float64(4),
		"tpm_limit":       "2000",
	})
	if !ok {
		t.Fatal("合法入参不应报错")
	}
	if v.IPWhitelist != "10.0.0.1,10.0.0.2" {
		t.Fatalf("白名单规范化不对: %q", v.IPWhitelist)
	}
	if v.IPBlacklist != "8.8.8.8" || v.AllowedModels != "gpt-4o" || v.AllowedSources != "3,7" {
		t.Fatalf("列表规范化不对: %+v", v)
	}
	if v.MaxConcurrent != 4 || v.TPMLimit != 2000 {
		t.Fatalf("上限解析不对: %+v", v)
	}
	if _, ok := parseKeyAccessLimits(map[string]any{"max_concurrent": -1}); ok {
		t.Fatal("负并发上限必须非法")
	}
	if _, ok := parseKeyAccessLimits(map[string]any{"tpm_limit": "abc"}); ok {
		t.Fatal("非数字 TPM 必须非法")
	}
	if _, ok := parseKeyAccessLimits(map[string]any{"max_concurrent": 1.5}); ok {
		t.Fatal("小数并发上限必须非法")
	}
	// 未提交字段 → 零值（不限）
	if v, ok := parseKeyAccessLimits(map[string]any{}); !ok || v.IPWhitelist != "" || v.MaxConcurrent != 0 {
		t.Fatalf("空入参应全零，got %+v ok=%v", v, ok)
	}
}

// keyAccessRow 回显：空列回空串/0，不 panic
func TestKeyAccessRowEcho(t *testing.T) {
	row := keyAccessPayload(map[string]any{"id": int64(1), "allowed_models": "gpt-4o", "max_concurrent": int64(2)})
	if row["allowed_models"] != "gpt-4o" || row["max_concurrent"] != 2 {
		t.Fatalf("回显不对: %+v", row)
	}
	if row["ip_whitelist"] != "" || row["tpm_limit"] != 0 {
		t.Fatalf("缺失列应回空/0: %+v", row)
	}
}
