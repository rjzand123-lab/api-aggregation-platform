// 测试 X-Request-Id 生成/校验、中间件复用与访问摘要日志。
package observability

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"log"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestValidRequestIDBoundaries(t *testing.T) {
	cases := []struct {
		in   string
		want bool
	}{
		{strings.Repeat("a", 8), true},
		{strings.Repeat("a", 64), true},
		{strings.Repeat("a", 7), false},
		{strings.Repeat("a", 65), false},
		{"abc/defgh", false},
		{"abc defgh", false},
		{"abc\ndefgh", false},
		{"abc_def-8.x", true},
		{"", false},
	}
	for _, c := range cases {
		if got := ValidRequestID(c.in); got != c.want {
			t.Errorf("ValidRequestID(%q)=%v want %v", c.in, got, c.want)
		}
	}
}

func TestNewRequestIDFormat(t *testing.T) {
	a := NewRequestID()
	b := NewRequestID()
	if len(a) != 32 || !ValidRequestID(a) {
		t.Fatalf("bad request id %q", a)
	}
	if a == b {
		t.Fatalf("duplicate request id %q", a)
	}
}

func TestRequestIDMiddlewareReuseAndGenerate(t *testing.T) {
	var gotCtx string
	h := RequestIDMiddleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotCtx = RequestIDFrom(r.Context())
		w.WriteHeader(http.StatusCreated)
	}))

	req := httptest.NewRequest(http.MethodPost, "/v1/chat?token=secret", nil)
	req.Header.Set(HeaderRequestID, "abcdef1234567890")
	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, req)
	if rr.Header().Get(HeaderRequestID) != "abcdef1234567890" || gotCtx != "abcdef1234567890" {
		t.Fatalf("reuse failed: header=%q ctx=%q", rr.Header().Get(HeaderRequestID), gotCtx)
	}

	req = httptest.NewRequest(http.MethodGet, "/api/x", nil)
	req.Header.Set(HeaderRequestID, "bad id")
	rr = httptest.NewRecorder()
	h.ServeHTTP(rr, req)
	gen := rr.Header().Get(HeaderRequestID)
	if !ValidRequestID(gen) || gotCtx != gen {
		t.Fatalf("generate failed: header=%q ctx=%q", gen, gotCtx)
	}
}

func TestRequestIDMiddlewareAccessLog(t *testing.T) {
	var buf bytes.Buffer
	old := log.Writer()
	oldFlags := log.Flags()
	log.SetOutput(&buf)
	log.SetFlags(0)
	defer func() { log.SetOutput(old); log.SetFlags(oldFlags) }()

	h := RequestIDMiddleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusTeapot)
	}))
	req := httptest.NewRequest(http.MethodGet, "/v1/models?api_key=SECRET", nil)
	req.Header.Set(HeaderRequestID, "abcdef1234567890")
	h.ServeHTTP(httptest.NewRecorder(), req)
	out := buf.String()
	for _, want := range []string{"request_id=abcdef1234567890", "method=GET", "path=/v1/models", "status=418"} {
		if !strings.Contains(out, want) {
			t.Errorf("access log missing %q: %q", want, out)
		}
	}
	if strings.Contains(out, "SECRET") {
		t.Errorf("query string leaked into log: %q", out)
	}
}

func TestRequestIDFromMissing(t *testing.T) {
	if RequestIDFrom(context.Background()) != "" {
		t.Fatal("want empty request id")
	}
	if WithRequestID(context.Background(), "") == nil {
		t.Fatal("nil ctx")
	}
}

// flushHijackWriter 底层同时实现 Flusher/Hijacker，验证包装后能力不丢
type flushHijackWriter struct {
	*httptest.ResponseRecorder
	flushed  bool
	hijacked bool
}

func (w *flushHijackWriter) Flush() { w.flushed = true }

func (w *flushHijackWriter) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	w.hijacked = true
	return nil, nil, errors.New("stub")
}

func TestRequestIDMiddlewarePreservesFlusherAndHijacker(t *testing.T) {
	var gotFlusher, gotHijacker bool
	h := RequestIDMiddleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f, ok := w.(http.Flusher)
		gotFlusher = ok
		_, hj := w.(http.Hijacker)
		gotHijacker = hj
		if ok {
			f.Flush()
		}
	}))
	base := &flushHijackWriter{ResponseRecorder: httptest.NewRecorder()}
	h.ServeHTTP(base, httptest.NewRequest(http.MethodGet, "/v1/stream", nil))
	if !gotFlusher || !gotHijacker || !base.flushed {
		t.Fatalf("wrapper lost capabilities: flusher=%v hijacker=%v flushed=%v", gotFlusher, gotHijacker, base.flushed)
	}
}
