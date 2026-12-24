// 上游响应头超时的回归测试：只管流式开门前，开门后的长回答与非流式不受它限制。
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

// useHeaderTimeoutClient 替换共享客户端；本包测试不得并行。
// 用 Transport.ResponseHeaderTimeout 模拟流式首字节超时（生产由 context 计时守卫驱动）。
func useHeaderTimeoutClient(t *testing.T, timeout time.Duration) {
	t.Helper()
	oldHTTP, oldStream := httpClient, streamHTTPClient
	base := &http.Transport{}
	streamTransport := base.Clone()
	streamTransport.ResponseHeaderTimeout = timeout
	httpClient = &http.Client{Transport: base}
	streamHTTPClient = &http.Client{Transport: streamTransport}
	t.Cleanup(func() {
		httpClient, streamHTTPClient = oldHTTP, oldStream
		base.CloseIdleConnections()
		streamTransport.CloseIdleConnections()
	})
}

func TestForwardOnceHeaderTimeout(t *testing.T) {
	releaseHandler := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// 收到请求但始终不写响应头，模拟上游挂起。
		// 测试结束由 releaseHandler 放行，避免 httptest.Server.Close 等待 handler。
		select {
		case <-r.Context().Done():
		case <-releaseHandler:
		}
	}))
	defer func() {
		close(releaseHandler)
		srv.Close()
	}()
	useHeaderTimeoutClient(t, 80*time.Millisecond)

	start := time.Now()
	// 短响应头等待只对 Trae 流式生效，这里必须给出 trae 源。
	res := (&App{}).ForwardOnceCtx(context.Background(), map[string]any{"protocol": "trae"}, &UpstreamRequest{
		URL:     srv.URL,
		Payload: []byte(`{}`),
	}, true)
	if res.Err == nil {
		t.Fatal("上游未返回响应头时应超时，实际成功")
	}
	if res.StreamBody != nil {
		_ = res.StreamBody.Close()
	}
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Fatalf("80ms 的响应头超时拖了 %s，说明超时未生效", elapsed)
	}
	var netErr net.Error
	if !errors.As(res.Err, &netErr) || !netErr.Timeout() {
		t.Fatalf("错误应是网络超时，实际为 %T: %v", res.Err, res.Err)
	}
}

func TestForwardOnceStreamBodyNotLimitedByHeaderTimeout(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		flusher, ok := w.(http.Flusher)
		if !ok {
			t.Error("测试服务器不支持 Flusher")
			return
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("a"))
		flusher.Flush()
		// 响应头早已返回；第二段数据晚于 ResponseHeaderTimeout 到达。
		time.Sleep(180 * time.Millisecond)
		_, _ = w.Write([]byte("b"))
		flusher.Flush()
	}))
	defer srv.Close()
	useHeaderTimeoutClient(t, 60*time.Millisecond)

	res := (&App{}).ForwardOnceCtx(context.Background(), map[string]any{"protocol": "trae"}, &UpstreamRequest{
		URL:     srv.URL,
		Payload: []byte(`{}`),
	}, true)
	if res.Err != nil {
		t.Fatalf("读取流式响应体不应受响应头超时限制: %v", res.Err)
	}
	if res.StreamBody == nil {
		t.Fatal("流式成功响应应返回 StreamBody")
	}
	defer res.StreamBody.Close()
	body, err := io.ReadAll(res.StreamBody)
	if err != nil {
		t.Fatalf("响应头返回后，较晚到达的响应体不应被误断: %v", err)
	}
	if string(body) != "ab" {
		t.Fatalf("响应体应为 ab，实际 %q", body)
	}
}

func TestForwardOnceNonStreamNotLimitedByHeaderTimeout(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// 非流式可能生成完整回答后才写响应头，等待时间可以超过流式阈值。
		time.Sleep(180 * time.Millisecond)
		_, _ = w.Write([]byte("ok"))
	}))
	defer srv.Close()
	useHeaderTimeoutClient(t, 60*time.Millisecond)

	res := (&App{}).ForwardOnceCtx(context.Background(), map[string]any{}, &UpstreamRequest{
		URL:     srv.URL,
		Payload: []byte(`{}`),
	}, false)
	if res.Err != nil {
		t.Fatalf("非流式请求不应套用流式响应头超时: %v", res.Err)
	}
	if string(res.Body) != "ok" {
		t.Fatalf("响应体应为 ok，实际 %q", res.Body)
	}
}

func TestProductionUpstreamTimeoutWiring(t *testing.T) {
	a := &App{}
	streamTk := a.UpstreamTimeoutsFor(true)
	if streamTk.Connect != 10*time.Second || streamTk.FirstByte != 60*time.Second ||
		streamTk.StreamIdle != 60*time.Second || streamTk.Total != 600*time.Second {
		t.Fatalf("流式分层超时默认值错误：%+v", streamTk)
	}
	if nonStream := a.UpstreamTimeoutsFor(false); nonStream.FirstByte != 120*time.Second {
		t.Fatalf("非流式首字节默认应为 120s，实际 %s", nonStream.FirstByte)
	}
	if trae := a.upstreamTimeouts(map[string]any{"protocol": "trae"}, true); trae.FirstByte != 30*time.Second {
		t.Fatalf("Trae 流式首字节应夹紧到 30s，实际 %s", trae.FirstByte)
	}
	for name, c := range map[string]*http.Client{"http": httpClient, "stream": streamHTTPClient} {
		if c.Timeout != 0 {
			t.Fatalf("%s 客户端不得设 Client.Timeout，实际 %s", name, c.Timeout)
		}
		tr, ok := c.Transport.(*http.Transport)
		if !ok {
			t.Fatalf("%s 客户端 Transport 类型为 %T", name, c.Transport)
		}
		if tr.ResponseHeaderTimeout != 0 {
			t.Fatalf("%s Transport 不得设固定 ResponseHeaderTimeout，实际 %s", name, tr.ResponseHeaderTimeout)
		}
	}
}
