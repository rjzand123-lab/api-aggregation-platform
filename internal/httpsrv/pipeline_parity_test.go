// 统一流水线的离线行为测试：入站适配协议分支、ctx 透传（请求 ID / 原始快照 / 诊断袋）、
// 占位行收尾状态机与 /v1/messages 前置错误形状。不依赖真实 DB 或上游。
package httpsrv

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"aiapigo/internal/app"
	"aiapigo/internal/mydb"
	"aiapigo/internal/observability"
)

// 入站适配的协议分支选择与回调装配
func TestInboundProtocolFlags(t *testing.T) {
	s := &Server{App: &app.App{}}
	cases := []struct {
		name string
		in   v1Inbound
		anth bool
		resp bool
	}{
		{"messages", s.messagesInbound(), true, false},
		{"chat", s.chatInbound(false), false, false},
		{"responses", s.chatInbound(true), false, true},
	}
	for _, c := range cases {
		if c.in.anthropic != c.anth || c.in.isResponses != c.resp {
			t.Errorf("%s: anthropic=%v isResponses=%v", c.name, c.in.anthropic, c.in.isResponses)
		}
		if c.in.preflight == nil || c.in.selectSource == nil || c.in.prepare == nil || c.in.writeOutput == nil {
			t.Errorf("%s: 四个回调都不得为空", c.name)
		}
	}
}

// preflight 拒绝后不得继续选源/预处理，错误响应由 preflight 写出
func TestPipelinePreflightRejectSkipsDownstream(t *testing.T) {
	s := &Server{App: &app.App{}}
	selectCalled, prepareCalled := false, false
	in := v1Inbound{
		preflight: func(w http.ResponseWriter, r *http.Request, c *app.Client) (map[string]any, bool) {
			clientAPIError(w, "参数不合法", http.StatusBadRequest, "invalid_request_error")
			return nil, false
		},
		selectSource: func(http.ResponseWriter, *http.Request, map[string]any, *app.Client) (map[string]any, string, app.SessionIdentity, bool) {
			selectCalled = true
			return nil, "", app.SessionIdentity{}, false
		},
		prepare: func(http.ResponseWriter, *http.Request, map[string]any, map[string]any, string, *app.Client, *app.QualityBag) (map[string]any, qualityMeta, bool) {
			prepareCalled = true
			return nil, qualityMeta{}, false
		},
	}
	rec := httptest.NewRecorder()
	s.handleV1Pipeline(rec, httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader("{}")), nil, in)
	if selectCalled || prepareCalled {
		t.Fatal("preflight 拒绝后不得继续选源/预处理")
	}
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("状态码 = %d, want 400", rec.Code)
	}
}

// 流水线把请求 ID、原始快照与诊断袋放进 ctx；工作副本改写不影响快照
func TestPipelineCtxCarriesRequestIDRawAndBag(t *testing.T) {
	s := &Server{App: &app.App{}} // 无 DB/Redis：占位行返回 0，不落库
	const rid = "parity-request-id-0001"
	bodyRef := map[string]any{"model": "m1", "stream": true}
	seen := false
	in := v1Inbound{
		preflight: func(http.ResponseWriter, *http.Request, *app.Client) (map[string]any, bool) {
			return bodyRef, true
		},
		selectSource: func(w http.ResponseWriter, r *http.Request, body map[string]any, c *app.Client) (map[string]any, string, app.SessionIdentity, bool) {
			seen = true
			if got := observability.RequestIDFrom(r.Context()); got != rid {
				t.Errorf("ctx 请求 ID = %q, want %q", got, rid)
			}
			raw := rawRequestFrom(r.Context())
			if raw == nil || raw.ClientModel != "m1" || !raw.IsStream || raw.IsResponses {
				t.Errorf("raw 快照不对: %+v", raw)
			}
			if pipelineBag(r, nil) == nil {
				t.Error("ctx 必须带诊断袋")
			}
			if app.PendingLogIDFrom(r.Context()) != 0 {
				t.Error("占位行未落库时 pending id 应为 0")
			}
			body["model"] = "mutated"
			if raw != nil && raw.Body["model"] != "m1" {
				t.Errorf("raw 快照被改写: %v", raw.Body["model"])
			}
			return nil, "", app.SessionIdentity{}, false
		},
	}
	req := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader("{}"))
	req = req.WithContext(observability.WithRequestID(context.Background(), rid))
	s.handleV1Pipeline(httptest.NewRecorder(), req, nil, in)
	if !seen {
		t.Fatal("流水线未走到选源")
	}
}

// pendingGuard：未标记时 abandon 收尾；标记后不再兜底；id=0/nil 不 panic
func TestPendingGuardSemantics(t *testing.T) {
	pool := mydb.Open(mydb.Config{Host: "127.0.0.1", Port: 1, Timeout: 20 * time.Millisecond})
	var mu sync.Mutex
	var sqls []string
	pool.SetStatsHook(func(sql string, write bool) {
		if !write {
			return
		}
		mu.Lock()
		sqls = append(sqls, sql)
		mu.Unlock()
	})
	take := func() []string {
		mu.Lock()
		defer mu.Unlock()
		out := sqls
		sqls = nil
		return out
	}
	// 挂载的是 SQL 观察钩子：执行会因连接失败被忽略，但语句已可断言。
	a := &app.App{DB: pool}

	g := &pendingGuard{id: 7, app: a}
	g.abandonIfNeeded()
	got := take()
	if len(got) != 1 || !strings.Contains(got[0], "UPDATE request_logs SET status = 0") ||
		!strings.Contains(got[0], "WHERE id = 7") || !strings.Contains(got[0], "请求在上游之前结束") {
		t.Fatalf("未标记时 abandon 必须收尾占位行: %v", got)
	}

	g.finish("选源失败：测试原因")
	got = take()
	if len(got) != 1 || !strings.Contains(got[0], "选源失败：测试原因") || !strings.Contains(got[0], "WHERE id = 7") {
		t.Fatalf("finish 必须带原因写占位行: %v", got)
	}

	g2 := &pendingGuard{id: 8, app: a}
	g2.markWritten()
	g2.abandonIfNeeded()
	if got := take(); len(got) != 0 {
		t.Fatalf("markWritten 后不得再走 abandon: %v", got)
	}

	var nilGuard *pendingGuard
	nilGuard.markWritten()
	nilGuard.finish("x")
	nilGuard.abandonIfNeeded()
	zero := &pendingGuard{id: 0, app: a}
	zero.finish("y")
	zero.abandonIfNeeded()
	if got := take(); len(got) != 0 {
		t.Fatalf("nil 守卫或 id=0 不得发 SQL: %v", got)
	}
}

// withPipelineBag / pipelineBag 的 ctx 传递与兜底回退
func TestPipelineBagCtxAndFallback(t *testing.T) {
	a := &app.App{}
	bag := a.NewQualityBag()
	r := httptest.NewRequest(http.MethodPost, "/v1/messages", nil)
	r = r.WithContext(withPipelineBag(r.Context(), bag))
	if got := pipelineBag(r, nil); got != bag {
		t.Fatal("ctx 里的诊断袋必须优先返回")
	}
	fallback := a.NewQualityBag()
	plain := httptest.NewRequest(http.MethodGet, "/", nil)
	if got := pipelineBag(plain, fallback); got != fallback {
		t.Fatal("ctx 无诊断袋时必须回退到 fallback")
	}
	if got := pipelineBag(nil, fallback); got != fallback {
		t.Fatal("nil 请求必须回退到 fallback")
	}
	nilCtx := context.WithValue(context.Background(), pipelineBagKey{}, (*app.QualityBag)(nil))
	reqNil := httptest.NewRequest(http.MethodGet, "/", nil).WithContext(nilCtx)
	if got := pipelineBag(reqNil, fallback); got != fallback {
		t.Fatal("ctx 中为 nil 诊断袋时必须回退")
	}

	raw := app.NewRawRequest(map[string]any{"model": "m"}, "m", true, false)
	rctx := context.WithValue(context.Background(), rawRequestKey{}, raw)
	if rawRequestFrom(rctx) != raw {
		t.Fatal("rawRequestFrom 必须取回同一个快照指针")
	}
	if rawRequestFrom(nil) != nil || rawRequestFrom(context.Background()) != nil {
		t.Fatal("无快照时 rawRequestFrom 必须返回 nil")
	}
}

// /v1/messages 非法 JSON：Anthropic 形状，code 与文案走 bodyDecode*
func TestMessagesPreflightBadJSONShape(t *testing.T) {
	s := &Server{App: &app.App{}}
	req := httptest.NewRequest(http.MethodPost, "/v1/messages", strings.NewReader("{not json"))
	rec := httptest.NewRecorder()
	body, ok := s.messagesPreflight(rec, req, nil)
	if ok || body != nil {
		t.Fatalf("非法 JSON 必须拒绝: ok=%v body=%v", ok, body)
	}
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("状态码 = %d, want 400", rec.Code)
	}
	var env anthropicErrorBody
	if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
		t.Fatalf("响应不是合法 JSON: %v, body=%s", err, rec.Body.String())
	}
	wantCode := bodyDecodeCode(errors.New("x"))
	if env.Type != "error" || env.Error.Type != errorTypeForStatus(wantCode) ||
		env.Error.Message != bodyDecodeMsg(errors.New("x")) {
		t.Fatalf("Anthropic 错误形状不对: %s", rec.Body.String())
	}
}
