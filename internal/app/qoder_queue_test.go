// Qoder 排队等待的回归测试：queue/status 解析与排队错误识别。
package app

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

const qoderQueueStatusQueued = `{"isQueued":true,"serviceAvailable":false,"waitTime":30,"retryAfterSeconds":30,"modelKey":"dfmodel","queueType":"p2"}`
const qoderQueueStatusReady = `{"isQueued":false,"serviceAvailable":true,"modelKey":"dfmodel","queueType":"p2"}`

func TestQoderQueueParseStatus(t *testing.T) {
	st, ok := qoderQueueParseStatus([]byte(qoderQueueStatusQueued))
	if !ok || !st.IsQueued || st.ServiceAvailable || st.WaitTime != 30 || st.RetryAfter != 30 {
		t.Fatalf("解析排队状态失败: %+v ok=%v", st, ok)
	}
	if st.QueueType != "p2" {
		t.Fatalf("queueType 应为 p2，实际 %q", st.QueueType)
	}
}

func TestQoderQueueParseStatusReady(t *testing.T) {
	st, ok := qoderQueueParseStatus([]byte(qoderQueueStatusReady))
	if !ok || st.IsQueued || !st.ServiceAvailable {
		t.Fatalf("解析放行状态失败: %+v ok=%v", st, ok)
	}
}

func TestQoderQueueParseStatusArray(t *testing.T) {
	st, ok := qoderQueueParseStatus([]byte("[" + qoderQueueStatusQueued + "]"))
	if !ok || !st.IsQueued {
		t.Fatalf("数组壳解析失败: %+v ok=%v", st, ok)
	}
}

func TestQoderQueueInterval(t *testing.T) {
	if got := qoderQueueInterval(qoderQueuePollResult{RetryAfter: 30}); got != 30 {
		t.Fatalf("retryAfter=30 应为 30，实际 %d", got)
	}
	if got := qoderQueueInterval(qoderQueuePollResult{RetryAfter: 0}); got != qoderQueueDefaultInterval {
		t.Fatalf("无秒数应回落默认 %d，实际 %d", qoderQueueDefaultInterval, got)
	}
	if got := qoderQueueInterval(qoderQueuePollResult{RetryAfter: 9999}); got != qoderQueueMaxInterval {
		t.Fatalf("超上限应夹到 %d，实际 %d", qoderQueueMaxInterval, got)
	}
}

func TestQoderExtractQueueMeta(t *testing.T) {
	meta := QoderExtractQueueMeta("上游业务码 10605：" + qoderQueueBody)
	if meta.QueueType != "p2" || meta.ModelKey != "dfmodel" {
		t.Fatalf("取 queueType/modelKey 失败: %+v", meta)
	}
}

func TestQoderQueueStatusURL(t *testing.T) {
	got := qoderQueueStatusURL(QoderRegionChina, "rs-1", "dfmodel", "p2")
	want := QoderGateway + qoderQueueStatusPath + "?modelKey=dfmodel&queueType=p2&requestSetId=rs-1"
	if got != want {
		t.Fatalf("URL 不符: %s != %s", got, want)
	}
}

func TestQoderQueueWaitPollsUntilReady(t *testing.T) {
	polls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		polls++
		if polls < 2 {
			w.Write([]byte(`{"isQueued":true,"serviceAvailable":false,"waitTime":1}`))
			return
		}
		w.Write([]byte(`{"isQueued":false,"serviceAvailable":true}`))
	}))
	defer srv.Close()
	qoderQueueBaseOverride = srv.URL
	defer func() { qoderQueueBaseOverride = "" }()

	a := &App{}
	c := &QoderCredential{Token: "tok", UID: "u1", MachineID: "m1"}
	ok := a.qoderQueueWait(context.Background(), c, "rs-1", "rid-1", "sid-1", "dfmodel", "p2")
	if !ok {
		t.Fatalf("排队等待应放行，实际 false（polls=%d）", polls)
	}
	if polls < 2 {
		t.Fatalf("应至少轮询两次（先排队后放行），实际 %d 次", polls)
	}
}

func TestQoderQueueWaitRespectsCancel(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"isQueued":true,"serviceAvailable":false,"waitTime":30}`))
	}))
	defer srv.Close()
	qoderQueueBaseOverride = srv.URL
	defer func() { qoderQueueBaseOverride = "" }()

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	a := &App{}
	c := &QoderCredential{Token: "tok", UID: "u1", MachineID: "m1"}
	if a.qoderQueueWait(ctx, c, "rs-1", "rid-1", "sid-1", "dfmodel", "p2") {
		t.Fatal("已取消的 ctx 不应返回放行")
	}
}

// 线上实测 ready 响应也带 retryAfterSeconds:2：放行后必须按它先等再重发，
// 否则立刻重发会再次撞上 10605。
func TestQoderQueueWaitHonorsRetryAfterWhenReady(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"isQueued":false,"serviceAvailable":true,"retryAfterSeconds":1}`))
	}))
	defer srv.Close()
	qoderQueueBaseOverride = srv.URL
	defer func() { qoderQueueBaseOverride = "" }()

	a := &App{}
	c := &QoderCredential{Token: "tok", UID: "u1", MachineID: "m1"}
	start := time.Now()
	if !a.qoderQueueWait(context.Background(), c, "rs-1", "rid-1", "sid-1", "dfmodel", "p2") {
		t.Fatal("ready 后应放行")
	}
	if elapsed := time.Since(start); elapsed < 900*time.Millisecond {
		t.Fatalf("ready 带 retryAfterSeconds=1 时应至少等 1 秒，实际 %v", elapsed)
	}
}

// 轮询失败时不能零间隔忙等：无超时预算内应持续退避，直到 ctx 截止返回 false。
func TestQoderQueueWaitPollFailureBacksOff(t *testing.T) {
	polls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		polls++
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer srv.Close()
	qoderQueueBaseOverride = srv.URL
	defer func() { qoderQueueBaseOverride = "" }()

	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	a := &App{}
	c := &QoderCredential{Token: "tok", UID: "u1", MachineID: "m1"}
	if a.qoderQueueWait(ctx, c, "rs-1", "rid-1", "sid-1", "dfmodel", "p2") {
		t.Fatal("轮询全失败不应放行")
	}
	if polls > 3 {
		t.Fatalf("失败后应退避而非忙等，300ms 内不应轮询 %d 次", polls)
	}
}

// Qoder 排队是「HTTP 200 + 流内 10605 错误信封帧」，不是 HTTP 403。
// 首帧窥视应能把 200 改写成排队失败形态，普通 200 流则原样保留。
func TestQoderQueueMarkIfQueuedFromStream(t *testing.T) {
	queuedBody := `data: {"statusCodeValue":403,"body":"{\"code\":\"10605\",\"message\":\"{\\\"isQueued\\\":true,\\\"modelKey\\\":\\\"dfmodel\\\",\\\"queueType\\\":\\\"p2\\\",\\\"retryAfterSeconds\\\":30}\"}"}`
	res := &UpstreamResponse{
		HTTP:       200,
		StreamBody: io.NopCloser(strings.NewReader(queuedBody)),
	}
	qoderQueueMarkIfQueued(res)
	if res.HTTP != 429 {
		t.Fatalf("排队帧应改写为 429，实际 %d", res.HTTP)
	}
	if res.StreamBody != nil {
		t.Fatal("命中排队应关闭流（StreamBody 置 nil）")
	}
	if !UpstreamQueueSignal(res.Body).Queued {
		t.Fatalf("改写后的 Body 应能识别排队：%s", string(res.Body))
	}

	normal := "data: {\"statusCodeValue\":200,\"body\":\"{\\\"choices\\\":[{\\\"delta\\\":{\\\"content\\\":\\\"hi\\\"}}]}\"}\n\n"
	res2 := &UpstreamResponse{
		HTTP:       200,
		StreamBody: io.NopCloser(strings.NewReader(normal)),
	}
	qoderQueueMarkIfQueued(res2)
	if res2.HTTP != 200 || res2.StreamBody == nil {
		t.Fatalf("普通 200 流不应改写：http=%d stream=%v", res2.HTTP, res2.StreamBody)
	}
	got, _ := io.ReadAll(res2.StreamBody)
	if string(got) != normal {
		t.Fatalf("普通流内容必须原样保留：%q != %q", string(got), normal)
	}
}

// 排队重试必须复用原 request_set_id / session_id / business 身份，
// 只更换 request_id 与 chat_record_id（与官方插件 streamQoderChat 一致）。
func TestQoderRebuildRetryKeepsTurnIdentity(t *testing.T) {
	c := &QoderCredential{Token: "tok", UID: "u1", MachineID: "m1"}
	body := map[string]any{
		"model": "dfmodel",
		"messages": []any{
			map[string]any{"role": "user", "content": "hi"},
		},
	}
	orig := qoderWirePayload(nil, nil, c, body, "dfmodel", "", QoderRegionChina)
	raw, err := json.Marshal(orig)
	if err != nil {
		t.Fatalf("marshal payload: %v", err)
	}
	up := &UpstreamRequest{
		URL:     "https://gateway.qoder.com.cn/algo/api/v2/service/pro/sse/agent_chat_generation?Encode=1",
		Payload: []byte(QoderEncodeBody(string(raw))),
	}
	sent := qoderParseSentPayload(up, "dfmodel")
	if sent == nil {
		t.Fatal("应从已发请求体还原出 request_set_id")
	}
	up2, err := qoderRebuildRetry(map[string]any{}, c, sent, up)
	if err != nil {
		t.Fatalf("重建重试请求失败: %v", err)
	}
	plain, ok := QoderDecodeBody(string(up2.Payload))
	if !ok {
		t.Fatal("重试请求体应可解码")
	}
	var next map[string]any
	if json.Unmarshal([]byte(plain), &next) != nil {
		t.Fatal("重试请求体应为 JSON")
	}
	for _, k := range []string{"request_set_id", "session_id", "chat_record_id"} {
		if k == "chat_record_id" {
			continue
		}
		if strOf(next, k) != strOf(orig, k) {
			t.Fatalf("%s 应保持不变：%q != %q", k, strOf(next, k), strOf(orig, k))
		}
	}
	if strOf(next, "request_id") == strOf(orig, "request_id") {
		t.Fatal("request_id 必须更换")
	}
	if strOf(next, "chat_record_id") != strOf(next, "request_id") {
		t.Fatal("chat_record_id 应等于新的 request_id")
	}
	ob, _ := orig["business"].(map[string]any)
	nb, _ := next["business"].(map[string]any)
	for _, k := range []string{"id", "stage", "model_key", "name"} {
		if fmt.Sprint(nb[k]) != fmt.Sprint(ob[k]) {
			t.Fatalf("business.%s 应保持不变：%v != %v", k, nb[k], ob[k])
		}
	}
	if intOf(nb, "begin_at") != intOf(ob, "begin_at") {
		t.Fatalf("business.begin_at 应保持不变：%v != %v", nb["begin_at"], ob["begin_at"])
	}
	if headerValue(up2.Headers, "X-Request-Id") != strOf(next, "request_id") {
		t.Fatal("X-Request-Id 应等于新的 request_id")
	}
	if headerValue(up2.Headers, "X-Session-ID") != strOf(orig, "session_id") {
		t.Fatal("X-Session-ID 应等于原 session_id")
	}
}

// Encode=1 编码必须可逆（排队重试要从已发请求体还原 request_set_id）。
func TestQoderEncodeDecodeRoundTrip(t *testing.T) {
	in := `{"request_id":"r1","request_set_id":"s1","text":"你好 qoder"}`
	out, ok := QoderDecodeBody(QoderEncodeBody(in))
	if !ok || out != in {
		t.Fatalf("编解码往返不一致：ok=%v out=%q", ok, out)
	}
}
