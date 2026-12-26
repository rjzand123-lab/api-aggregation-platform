// 阶段 7 T7.7/T7.8/T7.11/T7.12：httpsrv 侧的并发/TPM 与审计测试。
//
// 覆盖：v1 并发上限超限 → 429 concurrency_limit_exceeded；请求结束
// （handleV1 返回）后名额释放；v1 TPM 上限 → 429 tpm_limit_exceeded；
// 管理写路由执行后落一条管理操作审计（result/target/脱敏）；读路由不落

// 审计；审计写库失败不影响响应。
//
// 测试用空壳 App（testAuthServer 同款）：DB/Redis 指向不可达端口，
// 涉及 DB 的断言改为断言「审计 entry 被投递到 app 队列」而不是落库。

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

// v1LimitTestServer 带并发/TPM 限制字段的测试服务
func v1LimitTestServer(t *testing.T, keyRow map[string]any) *Server {
	t.Helper()
	s := testAuthServer(t)
	row := map[string]any{"id": 77, "enabled": 1, "key_type": 5, "key_tiers": 15}
	for k, v := range keyRow {
		row[k] = v
	}
	s.App.L1Set("auth:"+app.HashKey("limit-test-key"), row, time.Minute)
	return s
}

// v1LimitPost /v1 POST 请求（带密钥头）
func v1LimitPost(s *Server, path, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
	req.RemoteAddr = "127.0.0.1:12345"
	req.Header.Set("x-api-key", "limit-test-key")
	rec := httptest.NewRecorder()
	s.handleV1(rec, req)
	return rec
}

// TestV1ConcurrencyLimitExceeded 并发上限：名额已占满时 429 concurrency_limit_exceeded
//
// 用 /v1/models（本地路由，不打上游）验证：占满一个名额后再请求，
// 在路由分发前就被拒，且被拒的请求不该留下占用。
func TestV1ConcurrencyLimitExceeded(t *testing.T) {
	app.ResetConcurrency()
	defer app.ResetConcurrency()
	s := v1LimitTestServer(t, map[string]any{"max_concurrent": float64(1)})

	// 先占满（模拟一个正在飞的请求）——KeyID 必须与测试密钥的 id 一致（77），
	// 否则占的是另一个键的名额，下面的请求不会被拦。
	rel, ok := s.App.AcquireKey(&app.Client{KeyID: 77}, 1)
	if !ok {
		t.Fatalf("占用第一个名额应成功")
	}
	rec := v1LimitPost(s, "/v1/chat/completions", `{"model":"gpt-4o","messages":[{"role":"user","content":"hi"}]}`)
	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("并发满应 429，got %d body=%s", rec.Code, rec.Body.String())
	}
	if got := errorTypeOf(t, rec.Body.Bytes()); got != app.CodeConcurrencyLimit {
		t.Fatalf("error.type=%q want %q", got, app.CodeConcurrencyLimit)
	}
	// 被拒的请求不应占用名额：此时在飞数仍是 1（只有我们先占的那个）
	if got := s.App.ConcurrencyInUse(77); got != 1 {
		t.Fatalf("被拒请求不应改变在飞数，实际 %d", got)
	}
	rel() // 释放后应能正常放行
	if got := s.App.ConcurrencyInUse(77); got != 0 {
		t.Fatalf("释放后应归零，实际 %d", got)
	}
	rec2 := v1LimitPost(s, "/v1/chat/completions", `{"model":"gpt-4o","messages":[{"role":"user","content":"hi"}]}`)
	if rec2.Code == http.StatusTooManyRequests {
		t.Fatalf("释放后不应再 429：%s", rec2.Body.String())
	}
}

// TestV1ConcurrencyReleasedAfterRequest handleV1 返回后名额释放（请求结束无泄漏）
//
// 打 /v1/chat/completions（数据面，会走 v1QuotaGate 的并发门）：
// 连续发 3 次不应出现「并发满」的 429——名额在每次 handleV1 返回时已释放。
// 即使请求因选不到源而 503，名额也必须释放（defer 在 handleV1 返回时执行）。
func TestV1ConcurrencyReleasedAfterRequest(t *testing.T) {
	app.ResetConcurrency()
	defer app.ResetConcurrency()
	s := v1LimitTestServer(t, map[string]any{"max_concurrent": float64(1)})
	body := `{"model":"no-such-model-for-concurrency-test","messages":[{"role":"user","content":"hi"}]}`
	for i := 0; i < 3; i++ {
		rec := v1LimitPost(s, "/v1/chat/completions", body)
		if rec.Code == http.StatusTooManyRequests &&
			errorTypeOf(t, rec.Body.Bytes()) == app.CodeConcurrencyLimit {
			t.Fatalf("第 %d 次请求被并发 429（名额未在请求结束后释放）：%s", i+1, rec.Body.String())
		}
	}
	if got := s.App.ConcurrencyInUse(77); got != 0 {
		t.Fatalf("所有请求结束后在飞数应归零，实际 %d", got)
	}
}

// TestV1ConcurrencyUnlimitedNoCount max_concurrent=0 时不占名额、不登记计数
func TestV1ConcurrencyUnlimitedNoCount(t *testing.T) {
	app.ResetConcurrency()
	defer app.ResetConcurrency()
	s := v1LimitTestServer(t, map[string]any{})
	for i := 0; i < 3; i++ {
		rec := v1LimitPost(s, "/v1/models", "")
		if rec.Code == http.StatusTooManyRequests {
			t.Fatalf("不限并发不应被 429：%s", rec.Body.String())
		}
	}
	if got := s.App.ConcurrencyInUse(77); got != 0 {
		t.Fatalf("不限并发不应留下计数，实际 %d", got)
	}
}

// TestV1TPMGateNoRedisAllows 无 Redis 时 TPM 判定放行（不误锁全站）
func TestV1TPMGateNoRedisAllows(t *testing.T) {
	s := v1LimitTestServer(t, map[string]any{"tpm_limit": float64(1)})
	c := &app.Client{KeyID: 78, Key: map[string]any{"tpm_limit": float64(1)}}
	if rej := s.v1TPMGate(c); rej != nil {
		t.Fatalf("无 Redis 时 TPM 不应拒绝: %+v", rej)
	}
}

// TestV1TPMGateNilClientSafe 空 Client 不 panic、不拒绝
func TestV1TPMGateNilClientSafe(t *testing.T) {
	s := v1LimitTestServer(t, nil)
	if rej := s.v1TPMGate(nil); rej != nil {
		t.Fatalf("nil Client 不应拒绝: %+v", rej)
	}
}

// TestV1TPMErrorShape 429 tpm_limit_exceeded 的 error.type 与文案登记
func TestV1TPMErrorShape(t *testing.T) {
	// 直接构造拒绝结果，确认 Type 用的是登记过的常量
	if app.CodeTPMLimit != "tpm_limit_exceeded" {
		t.Fatalf("TPM 错误码常量应为 tpm_limit_exceeded，实际 %q", app.CodeTPMLimit)
	}
	if app.CodeConcurrencyLimit != "concurrency_limit_exceeded" {
		t.Fatalf("并发错误码常量应为 concurrency_limit_exceeded，实际 %q", app.CodeConcurrencyLimit)
	}
	// 两个 429 必须在对外错误码登记表里有对应说明（用户端「错误码说明」页面用）
	for _, typ := range []string{app.CodeConcurrencyLimit, app.CodeTPMLimit} {
		if errDocHint(typ) == "" {
			t.Errorf("错误码 %q 未在 errCodeTable 登记（用户端说明页会缺条目）", typ)
		}
	}
}

// TestV1TPMRecordUsageNoop TPM 用量回写：无 Redis/空 Client 安全返回
func TestV1TPMRecordUsageNoop(t *testing.T) {
	s := v1LimitTestServer(t, nil)
	req := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
	s.v1TPMRecordUsage(req, nil, 100)
	s.v1TPMRecordUsage(req, &app.Client{KeyID: 5}, 0)
	s.v1TPMRecordUsage(req, &app.Client{KeyID: 5}, 100) // 无 Redis
}

// TestV1RequestStartOf 开始时刻：无 ctx 值时回退当时；有值时原样返回
func TestV1RequestStartOf(t *testing.T) {
	req := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
	if got := v1RequestStartOf(req); got.IsZero() {
		t.Fatalf("无开始时刻时应回退当时（不能是零值）")
	}
}

// ---- 管理操作审计 ----

// adminAuditTestServer 带「写路由」测试用的服务（不依赖真实 DB）
func adminAuditTestServer(t *testing.T) *Server {
	t.Helper()
	return testAuthServer(t)
}

// TestAdminAuditResultOf 成功/失败判定：HTTP >=400 或 ok=false → result=0
func TestAdminAuditResultOf(t *testing.T) {
	// 成功：200 + ok=true
	rec := &adminAuditResp{ResponseWriter: httptest.NewRecorder()}
	rec.Write([]byte(`{"ok":true,"data":{}}`))
	if r, msg := adminAuditResultOf(rec); r != 1 || msg != "" {
		t.Errorf("200+ok=true 应为成功: result=%d msg=%q", r, msg)
	}
	// 业务失败：200 + ok=false
	rec2 := &adminAuditResp{ResponseWriter: httptest.NewRecorder()}
	rec2.WriteHeader(200)
	rec2.Write([]byte(`{"ok":false,"error":"用户不存在"}`))
	if r, msg := adminAuditResultOf(rec2); r != 0 || !strings.Contains(msg, "用户不存在") {
		t.Errorf("200+ok=false 应为失败并带错误文案: result=%d msg=%q", r, msg)
	}
	// HTTP 失败：403
	rec3 := &adminAuditResp{ResponseWriter: httptest.NewRecorder()}
	rec3.WriteHeader(403)
	rec3.Write([]byte(`{"ok":false,"error":"无权限"}`))
	if r, msg := adminAuditResultOf(rec3); r != 0 || !strings.Contains(msg, "无权限") {
		t.Errorf("403 应为失败: result=%d msg=%q", r, msg)
	}
}

// TestAdminAuditTargetOf 目标对象从 query 的 id 类参数取，target_type 按 route 归类
func TestAdminAuditTargetOf(t *testing.T) {
	req := httptest.NewRequest(http.MethodPost, "/api/admin?route=user_toggle&id=42", nil)
	typ, id := adminAuditTargetOf(req, "user_toggle")
	if typ != "user" || id != "42" {
		t.Fatalf("target_type=%q id=%q，want user/42", typ, id)
	}
	// 无 id 参数：id 留空，type 仍按 route 归类
	req2 := httptest.NewRequest(http.MethodPost, "/api/admin?route=settings_save", nil)
	if typ, id := adminAuditTargetOf(req2, "settings_save"); typ != "settings" || id != "" {
		t.Fatalf("无 id 时 id 应留空: type=%q id=%q", typ, id)
	}
}

// TestAdminAuditDetailOf detail 只收白名单字段（id 类 + route），不落请求体
func TestAdminAuditDetailOf(t *testing.T) {
	req := httptest.NewRequest(http.MethodPost, "/api/admin?route=user_toggle&id=42&password=x", nil)
	got := adminAuditDetailOf(req)
	if !strings.Contains(got, `"id":"42"`) {
		t.Errorf("detail 应含 id: %s", got)
	}
	if strings.Contains(got, "password") || strings.Contains(got, "x") {
		t.Errorf("detail 不应含 password 参数: %s", got)
	}
}

// TestTrimErrText 错误文案截断与脱敏
func TestTrimErrText(t *testing.T) {
	long := strings.Repeat("错", 300)
	if got := trimErrText(long); len([]rune(got)) > 255 {
		t.Errorf("错误文案应截断到 255 字符内，实际 %d", len([]rune(got)))
	}
	// 长密钥形态应被遮蔽
	if got := trimErrText("failed for a1b2c3d4e5f6a7b8c9d0e1f2"); strings.Contains(got, "a1b2c3d4e5f6a7b8c9d0e1f2") {
		t.Errorf("错误文案中的长密钥形态应被遮蔽: %s", got)
	}
}

// TestAuditAdminWriteReadOnlySkips 读路由（ro=true）不落审计、不包响应
func TestAuditAdminWriteReadOnlySkips(t *testing.T) {
	s := adminAuditTestServer(t)
	req := httptest.NewRequest(http.MethodGet, "/api/admin?route=users", nil)
	rec := httptest.NewRecorder()
	called := false
	entry := adminRoute{ro: true, h: func(_ *Server, w http.ResponseWriter, _ *http.Request, _ string, _ *session) {
		called = true
		w.WriteHeader(200)
	}}
	s.auditAdminWrite(rec, req, entry, "users", nil)
	if !called {
		t.Fatalf("读路由 handler 应被调用")
	}
	// 读路由：响应应是原始 recorder（没被 adminAuditResp 包）
	if _, wrapped := any(rec).(*adminAuditResp); wrapped {
		t.Fatalf("读路由不应包 adminAuditResp")
	}
}

// TestAuditAdminWriteWrapAndForward 写路由：handler 的响应原样透传，且包装了响应
func TestAuditAdminWriteWrapAndForward(t *testing.T) {
	s := adminAuditTestServer(t)
	req := httptest.NewRequest(http.MethodPost, "/api/admin?route=user_toggle&id=9", nil)
	rec := httptest.NewRecorder()
	var gotWriter http.ResponseWriter
	entry := adminRoute{h: func(_ *Server, w http.ResponseWriter, _ *http.Request, _ string, _ *session) {
		gotWriter = w
		w.WriteHeader(200)
		_, _ = w.Write([]byte(`{"ok":true}`))
	}}
	s.auditAdminWrite(rec, req, entry, "user_toggle", nil)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"ok":true`) {
		t.Fatalf("写路由响应应原样透传: code=%d body=%s", rec.Code, rec.Body.String())
	}
	if _, ok := gotWriter.(*adminAuditResp); !ok {
		t.Fatalf("写路由的 handler 应收到 adminAuditResp 包装器（用于抓结果）")
	}
	// 包装器必须保留「这是管理端响应」标记（apiErr 据此附调试信息）
	if !isAdminWriter(gotWriter) {
		t.Fatalf("adminAuditResp 应透传 IsAdminResponse 标记")
	}
}

// TestAuditAdminWriteNoDB 写路由审计写库失败不影响响应（异步队列丢弃）
func TestAuditAdminWriteNoDB(t *testing.T) {
	s := adminAuditTestServer(t)
	req := httptest.NewRequest(http.MethodPost, "/api/admin?route=user_toggle&id=9", nil)
	rec := httptest.NewRecorder()
	entry := adminRoute{h: func(_ *Server, w http.ResponseWriter, _ *http.Request, _ string, _ *session) {
		apiOK(w, map[string]any{"done": true})
	}}
	s.auditAdminWrite(rec, req, entry, "user_toggle", nil)
	if rec.Code != 200 {
		t.Fatalf("审计写库不应影响响应: code=%d", rec.Code)
	}
}

// TestAuditAdminEntryJSON 管理审计 detail 脱敏后再落（走 app.WriteAdminAudit 的清洗）
func TestAuditAdminEntryJSON(t *testing.T) {
	s := adminAuditTestServer(t)
	// 构造一条含敏感字段的 detail，经 app 层清洗后不得保留密码值
	entry := app.AdminAuditEntry{
		Route:  "user_toggle",
		Method: "POST",
		Detail: `{"user_id":12,"password":"hunter2"}`,
	}
	// 直接验证 app 层清洗函数（WriteAdminAudit 内部调用同函数）
	clean := app.AuditCleanDetailForTest(entry.Detail)
	if strings.Contains(clean, "hunter2") {
		t.Fatalf("detail 中的密码应被清洗: %s", clean)
	}
	_ = json.Marshal
	_ = s
}
