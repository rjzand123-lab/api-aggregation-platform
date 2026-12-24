// 流式响应超时测试：空闲断流与父 context 取消透传。
package app

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestUpstreamStreamIdleTimeout(t *testing.T) {
	usePlainUpstreamClients(t)
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, "data: {\"choices\":[{\"delta\":{\"content\":\"hi\"}}]}\n\n")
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
	setAppTimeoutSec(t, a, TimeoutStreamIdleKey, 1)

	res := a.ForwardOnceCtx(context.Background(), map[string]any{}, &UpstreamRequest{
		URL: srv.URL, Payload: []byte(`{}`),
	}, true)
	if res.Err != nil || res.StreamBody == nil {
		t.Fatalf("流式应拿到 StreamBody：err=%v", res.Err)
	}
	start := time.Now()
	body, err := io.ReadAll(res.StreamBody)
	_ = res.StreamBody.Close()
	if err == nil {
		t.Fatal("上游长时间无新数据应触发流式空闲超时断流")
	}
	if got := TimeoutStageOf(err); got != TimeoutStageStreamIdle {
		t.Fatalf("超时阶段应为 stream_idle，实际 %q：%v", got, err)
	}
	if !strings.Contains(string(body), "\"hi\"") {
		t.Fatalf("超时前已收到的内容应保留，实际 %q", body)
	}
	if elapsed := time.Since(start); elapsed < 800*time.Millisecond || elapsed > 3*time.Second {
		t.Fatalf("1s 流式空闲超时应约 1s 触发，实际 %s", elapsed)
	}
}

func TestUpstreamCancelPropagates(t *testing.T) {
	usePlainUpstreamClients(t)
	reached := make(chan struct{})
	serverDone := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		if f, ok := w.(http.Flusher); ok {
			f.Flush()
		}
		close(reached)
		<-r.Context().Done()
		close(serverDone)
	}))
	defer srv.Close()
	parent, cancel := context.WithCancel(context.Background())
	defer cancel()
	a := &App{}

	res := a.ForwardOnceCtx(parent, map[string]any{}, &UpstreamRequest{
		URL: srv.URL, Payload: []byte(`{}`),
	}, true)
	if res.Err != nil || res.StreamBody == nil {
		t.Fatalf("流式应拿到 StreamBody：err=%v", res.Err)
	}
	select {
	case <-reached:
	case <-time.After(2 * time.Second):
		t.Fatal("上游未收到请求")
	}
	readErr := make(chan error, 1)
	go func() {
		_, err := io.ReadAll(res.StreamBody)
		readErr <- err
	}()
	cancel()
	select {
	case err := <-readErr:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("父 context 取消应透传为 context.Canceled，实际 %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("取消后流式读取未及时返回")
	}
	select {
	case <-serverDone:
	case <-time.After(2 * time.Second):
		t.Fatal("客户端取消未传递到上游服务端")
	}
	_ = res.StreamBody.Close()
}
