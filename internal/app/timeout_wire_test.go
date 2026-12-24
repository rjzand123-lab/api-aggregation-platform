// 分层超时端到端测试：用 httptest 上游与拨号桩验证四层超时与取消透传。
package app

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// usePlainUpstreamClients 替换共享客户端为不带 SSRF 限制的测试 Transport；本包测试不得并行。
func usePlainUpstreamClients(t *testing.T) {
	t.Helper()
	oldHTTP, oldStream := httpClient, streamHTTPClient
	base := &http.Transport{}
	httpClient = &http.Client{Transport: base}
	streamHTTPClient = &http.Client{Transport: base.Clone()}
	t.Cleanup(func() {
		httpClient, streamHTTPClient = oldHTTP, oldStream
		base.CloseIdleConnections()
	})
}

func TestUpstreamConnectTimeout(t *testing.T) {
	oldDial := upstreamDialContext
	upstreamDialContext = func(ctx context.Context, _, _ string) (net.Conn, error) {
		<-ctx.Done()
		return nil, ctx.Err()
	}
	t.Cleanup(func() { upstreamDialContext = oldDial })
	a := &App{l1: newTTLCache()}
	setAppTimeoutSec(t, a, TimeoutConnectKey, 1)

	start := time.Now()
	res := a.ForwardOnceCtx(context.Background(), map[string]any{}, &UpstreamRequest{
		URL: "http://upstream.invalid/v1/chat", Payload: []byte(`{}`),
	}, false)
	if res.Err == nil {
		t.Fatal("建连超时应返回错误")
	}
	if got := TimeoutStageOf(res.Err); got != TimeoutStageConnect {
		t.Fatalf("超时阶段应为 connect，实际 %q：%v", got, res.Err)
	}
	var te *UpstreamTimeoutError
	if !errors.As(res.Err, &te) || !te.Timeout() {
		t.Fatalf("错误应是可识别的超时错误：%T %v", res.Err, res.Err)
	}
	if !isNoResponseTimeout(res.Err) {
		t.Fatal("建连超时应归可重试无响应超时")
	}
	if elapsed := time.Since(start); elapsed < 800*time.Millisecond || elapsed > 3*time.Second {
		t.Fatalf("1s 建连超时应约 1s 触发，实际 %s", elapsed)
	}
}

func TestUpstreamFirstByteTimeout(t *testing.T) {
	usePlainUpstreamClients(t)
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-r.Context().Done():
		case <-release:
		}
	}))
	defer func() { close(release); srv.Close() }()
	a := &App{l1: newTTLCache()}
	setAppTimeoutSec(t, a, TimeoutFirstByteKey, 1)

	start := time.Now()
	res := a.ForwardOnceCtx(context.Background(), map[string]any{}, &UpstreamRequest{
		URL: srv.URL, Payload: []byte(`{}`),
	}, true)
	if res.Err == nil {
		t.Fatal("上游未返回响应头时应触发首字节超时")
	}
	if got := TimeoutStageOf(res.Err); got != TimeoutStageFirstByte {
		t.Fatalf("超时阶段应为 first_byte，实际 %q：%v", got, res.Err)
	}
	if res.HTTP != 0 || !isNoResponseTimeout(res.Err) {
		t.Fatalf("首字节超时前未拿到响应，应记无响应超时：http=%d err=%v", res.HTTP, res.Err)
	}
	if elapsed := time.Since(start); elapsed < 800*time.Millisecond || elapsed > 3*time.Second {
		t.Fatalf("1s 首字节超时应约 1s 触发，实际 %s", elapsed)
	}
}

func TestUpstreamNonStreamFirstByteFloor(t *testing.T) {
	usePlainUpstreamClients(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(300 * time.Millisecond)
		_, _ = io.WriteString(w, "ok")
	}))
	defer srv.Close()
	a := &App{l1: newTTLCache()}
	setAppTimeoutSec(t, a, TimeoutFirstByteKey, 1)

	res := a.ForwardOnceCtx(context.Background(), map[string]any{}, &UpstreamRequest{
		URL: srv.URL, Payload: []byte(`{}`),
	}, false)
	if res.Err != nil {
		t.Fatalf("非流式首字节不应被 1s 配置打断（下限 120s）：%v", res.Err)
	}
	if string(res.Body) != "ok" {
		t.Fatalf("响应体应为 ok，实际 %q", res.Body)
	}
}

func TestUpstreamTotalTimeout(t *testing.T) {
	usePlainUpstreamClients(t)
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		if f, ok := w.(http.Flusher); ok {
			f.Flush()
		}
		select {
		case <-r.Context().Done():
		case <-release:
		}
	}))
	defer func() { close(release); srv.Close() }()
	a := &App{l1: newTTLCache()}
	setAppTimeoutSec(t, a, TimeoutTotalKey, 1)

	start := time.Now()
	res := a.ForwardOnceCtx(context.Background(), map[string]any{}, &UpstreamRequest{
		URL: srv.URL, Payload: []byte(`{}`),
	}, false)
	if res.Err == nil {
		t.Fatal("响应体阻塞超过总时长应触发超时")
	}
	if got := TimeoutStageOf(res.Err); got != TimeoutStageTotal {
		t.Fatalf("超时阶段应为 total，实际 %q：%v", got, res.Err)
	}
	if res.HTTP != http.StatusOK {
		t.Fatalf("响应头已返回，HTTP 应保留 200，实际 %d", res.HTTP)
	}
	if elapsed := time.Since(start); elapsed < 800*time.Millisecond || elapsed > 3*time.Second {
		t.Fatalf("1s 总时长超时应约 1s 触发，实际 %s", elapsed)
	}
}
