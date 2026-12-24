package app

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"testing"
	"time"
)

func TestQoderEncodeDecodeRoundTrip(t *testing.T) {
	plain := `{"request_id":"abc","messages":[{"role":"user","content":"你好"}],"n":123}`
	enc := QoderObjectEncode(plain)
	if enc == plain || enc == "" {
		t.Fatalf("编码结果不应为空或与明文相同")
	}
	got, ok := QoderObjectDecode(enc)
	if !ok || got != plain {
		t.Fatalf("解码应还原明文，got=%q ok=%v", got, ok)
	}
}

func TestQoderObjectDecodeRejectsGarbage(t *testing.T) {
	if _, ok := QoderObjectDecode("not-base64@@"); ok {
		t.Fatal("非法编码不应解码成功")
	}
}

func TestQoderCOSYHeadersSigned(t *testing.T) {
	in := qoderCOSYInput{UID: "u1", Token: "t1", MachineID: "m1", DataPolicyAgree: true, OrganizationID: "org1"}
	body := []byte(`{"a":1}`)
	url := "https://gateway.qoder.com.cn/algo/api/v2/service/pro/sse/agent_chat_generation?Encode=1&x=1"
	headers, err := QoderCOSYHeaders(body, url, in)
	if err != nil {
		t.Fatalf("构造鉴权头失败: %v", err)
	}
	m := map[string]string{}
	for _, h := range headers {
		m[h.Name] = h.Value
	}
	if !strings.HasPrefix(m["Authorization"], "Bearer COSY.") {
		t.Fatalf("Authorization 形状不对: %q", m["Authorization"])
	}
	if m["Cosy-Key"] == "" || m["Cosy-User"] != "u1" || m["Cosy-Date"] == "" {
		t.Fatal("缺少 Cosy 关键头")
	}
	if m["Cosy-Data-Policy"] != "disagree" {
		t.Fatalf("数据策略头应与 OFM 一致为 disagree，实际 %q", m["Cosy-Data-Policy"])
	}
	if m["Cosy-Organization-Id"] != "org1" {
		t.Fatalf("应带组织头，实际 %q", m["Cosy-Organization-Id"])
	}
	if m["Cosy-MachineHostname"] == "" {
		t.Fatal("对话请求应带 Cosy-MachineHostname")
	}
	if m["Cosy-Business-Product"] != "app" || m["Cosy-Scene"] != "app" || m["Cosy-Clienttype"] != "10" {
		t.Fatalf("对话身份头应与 OFM app 客户端一致，实际 product=%q scene=%q clienttype=%q",
			m["Cosy-Business-Product"], m["Cosy-Scene"], m["Cosy-Clienttype"])
	}
	if _, ok := m["Cosy-Machinetoken"]; ok {
		t.Fatal("对话请求不应带 Cosy-Machinetoken（OFM app 客户端不带）")
	}
	// 签名覆盖 pathname 去掉 /algo 的部分
	if got := QoderSignPath(url); got != "/api/v2/service/pro/sse/agent_chat_generation" {
		t.Fatalf("签名路径不对: %q", got)
	}
}

func TestQoderWirePayloadShape(t *testing.T) {
	body := map[string]any{
		"model": "dfmodel",
		"messages": []any{
			map[string]any{"role": "system", "content": "sys"},
			map[string]any{"role": "user", "content": "hi"},
		},
		"max_tokens":       float64(999999),
		"reasoning_effort": "high",
	}
	params, reasoning := qoderWireParams(nil, nil, body, "dfmodel")
	if !reasoning {
		t.Fatal("显式 reasoning_effort 应判定为推理")
	}
	if params["max_tokens"] != qoderDefaultMaxTokens {
		t.Fatalf("max_tokens 缺省应为 %d，实际 %v", qoderDefaultMaxTokens, params["max_tokens"])
	}
	if params["reasoning_effort"] != "high" {
		t.Fatalf("应透传 reasoning_effort，实际 %v", params["reasoning_effort"])
	}
	if params["enable_thinking"] != true {
		t.Fatalf("parameters 应带 enable_thinking=true，实际 %v", params["enable_thinking"])
	}
	payload := qoderWirePayload(nil, nil, &QoderCredential{UID: "u", MachineID: "m"}, body, "dfmodel")
	if payload["session_type"] != QoderSessionType {
		t.Fatalf("session_type 应为 %q", QoderSessionType)
	}
	business, _ := payload["business"].(map[string]any)
	if business["stage"] != "start" {
		t.Fatalf("首轮 business.stage 应为 start，实际 %v", business["stage"])
	}
	modelCfg, _ := payload["model_config"].(map[string]any)
	if modelCfg["key"] != "dfmodel" {
		t.Fatalf("model_config.key 不对: %v", modelCfg["key"])
	}
}

func TestQoderWireMessagesSanitize(t *testing.T) {
	msgs := []any{
		map[string]any{"role": "user", "content": "hi"},
		map[string]any{"role": "assistant", "content": nil, "tool_calls": []any{
			map[string]any{"id": "", "function": map[string]any{"name": "f", "arguments": "not-json"}},
		}},
		map[string]any{"role": "tool", "tool_call_id": "c1", "content": ""},
	}
	out, _, lastUser := qoderWireMessages(msgs, "dfmodel")
	if lastUser != "hi" {
		t.Fatalf("末条用户文本不对: %q", lastUser)
	}
	if len(out) != 4 {
		t.Fatalf("应保留 1 条 system + 3 条消息，实际 %d", len(out))
	}
	asst := out[2].(map[string]any)
	if asst["content"] != "" {
		t.Fatalf("dfmodel 空 assistant content 应为空串，实际 %v", asst["content"])
	}
	call := asst["tool_calls"].([]any)[0].(map[string]any)
	if call["id"] != "call_1_0" {
		t.Fatalf("缺失 tool_call id 应按 OFM 规则补齐为 call_1_0，实际 %v", call["id"])
	}
	fn := call["function"].(map[string]any)
	if fn["arguments"] != "not-json" {
		t.Fatalf("tool_call 参数应原样透传，实际 %v", fn["arguments"])
	}
	tool := out[3].(map[string]any)
	if tool["content"] != "(no output)" {
		t.Fatalf("空 tool 输出应兜底，实际 %v", tool["content"])
	}
}

func TestQoderUnwrapAndAggregate(t *testing.T) {
	inner := `{"id":"chatcmpl-1","model":"dfmodel","choices":[{"delta":{"content":"hello"}}]}` + "\n\n" +
		`{"id":"chatcmpl-1","model":"dfmodel","choices":[{"delta":{"content":" world"},"finish_reason":"stop"}]}` + "\n\n" +
		"[DONE]\n\n"
	// 模拟上游两层信封：statusCodeValue + body 字符串
	var sb strings.Builder
	for _, part := range []string{inner} {
		for _, frame := range strings.Split(part, "\n\n") {
			if frame == "" {
				continue
			}
			env, _ := json.Marshal(map[string]any{"statusCodeValue": 200, "body": frame})
			sb.WriteString("data: " + string(env) + "\n\n")
		}
	}
	conv := NewQoderStreamConverter()
	out := conv.Feed(sb.String())
	if conv.SSEError() != "" {
		t.Fatalf("不应报错: %s", conv.SSEError())
	}
	if !strings.Contains(out, "hello") || !strings.Contains(out, "[DONE]") {
		t.Fatalf("流式输出应包含正文与结束标记: %q", out)
	}
	agg := QoderCompletionFromSSE(sb.String())
	var doc map[string]any
	if err := json.Unmarshal([]byte(agg), &doc); err != nil {
		t.Fatalf("聚合结果应为合法 JSON: %v", err)
	}
	choices := doc["choices"].([]any)
	msg := choices[0].(map[string]any)["message"].(map[string]any)
	if msg["content"] != "hello world" {
		t.Fatalf("聚合正文应为 hello world，实际 %v", msg["content"])
	}
}

func TestQoderStreamBusinessError(t *testing.T) {
	env, _ := json.Marshal(map[string]any{"statusCodeValue": 403, "body": "limited"})
	out := QoderCompletionFromSSE("data: " + string(env) + "\n\n")
	if !strings.Contains(out, "error") || !strings.Contains(out, "403") {
		t.Fatalf("业务错误应体现在聚合结果中: %s", out)
	}
}

func TestQoderToolSlotIndexClamp(t *testing.T) {
	cases := []struct {
		tc      map[string]any
		i, used int
		want    int
	}{
		{map[string]any{"index": float64(3)}, 0, 0, 3},
		{map[string]any{"index": float64(-1)}, 1, 1, 1},
		{map[string]any{"index": float64(1e9)}, 2, 2, 2},
		{map[string]any{"index": "2"}, 0, 0, 2},
		{map[string]any{}, 5, 5, 5},
	}
	for _, c := range cases {
		if got := qoderToolSlotIndex(c.tc, c.i, c.used); got != c.want {
			t.Fatalf("case %v i=%d used=%d: got %d want %d", c.tc, c.i, c.used, got, c.want)
		}
	}
}

func TestQoderQueueParseStatus(t *testing.T) {
	body := []byte(`{"data":[{"isQueued":true,"serviceAvailable":false,"waitTime":12,"queueType":"p2","modelKey":"dfmodel"}]}`)
	st, ok := qoderQueueParseStatus(body)
	if !ok || !st.IsQueued || st.WaitTime != 12 || st.QueueType != "p2" {
		t.Fatalf("排队状态解析不对: %+v ok=%v", st, ok)
	}
	meta := QoderExtractQueueMeta(`{"code":"403","message":"{\"code\":\"10605\",\"message\":\"{\\\"modelKey\\\":\\\"dfmodel\\\",\\\"queueType\\\":\\\"p2\\\"}\"}"}`)
	if meta.ModelKey != "dfmodel" || meta.QueueType != "p2" {
		t.Fatalf("排队 meta 解析不对: %+v", meta)
	}
}

func TestQoderRebuildRetryStageProcessing(t *testing.T) {
	body := map[string]any{
		"model":    "dfmodel",
		"messages": []any{map[string]any{"role": "user", "content": "hi"}},
	}
	c := &QoderCredential{UID: "u", Token: "t", MachineID: "m"}
	payload := qoderWirePayload(nil, nil, c, body, "dfmodel")
	raw, err := json.Marshal(payload)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	up := &UpstreamRequest{
		URL:     "https://gateway.qoder.com.cn/algo/api/v2/service/pro/sse/agent_chat_generation?Encode=1",
		Payload: []byte(QoderObjectEncode(string(raw))),
	}
	sent := qoderParseSentPayload(up, "dfmodel")
	if sent == nil {
		t.Fatal("应能从已发请求还原任务身份")
	}
	origSet := sent.RequestSetID
	origReq := sent.RequestID
	origBegin := payload["business"].(map[string]any)["begin_at"]
	up2, err := qoderRebuildRetry(nil, c, sent, up)
	if err != nil {
		t.Fatalf("重建重试请求失败: %v", err)
	}
	m := qoderDecodeSent(up2)
	if m == nil {
		t.Fatal("重建后的请求应可解码")
	}
	biz, _ := m["business"].(map[string]any)
	if biz["stage"] != "processing" {
		t.Fatalf("重发 business.stage 应为 processing，实际 %v", biz["stage"])
	}
	if m["request_set_id"] != origSet || biz["id"] != origSet {
		t.Fatalf("重发应保持 request_set_id / business.id，实际 %v / %v", m["request_set_id"], biz["id"])
	}
	if m["request_id"] == origReq {
		t.Fatal("重发应换新的 request_id")
	}
	if m["chat_record_id"] != m["request_id"] {
		t.Fatalf("chat_record_id 应等于本次 request_id，实际 %v vs %v", m["chat_record_id"], m["request_id"])
	}
	if b1, ok1 := qoderNum(biz["begin_at"]); !ok1 || fmt.Sprint(int64(b1)) != fmt.Sprint(origBegin) {
		t.Fatalf("重发应保持 business.begin_at，实际 %v vs %v", biz["begin_at"], origBegin)
	}
	if m["session_id"] != payload["session_id"] {
		t.Fatalf("重发应保持 session_id，实际 %v vs %v", m["session_id"], payload["session_id"])
	}
}

func TestQoderCredentialRoundTrip(t *testing.T) {
	c := &QoderCredential{Token: "jt-abc", RefreshToken: "rt", UID: "uid", MachineID: "mid", PAT: "pt-xyz", Region: "global", OrganizationID: "org", OrganizationTags: []string{"a"}, DataPolicyAgree: true}
	plain := QoderSerializeCredential(c)
	got := QoderParseCredential(plain)
	if got == nil || got.Token != c.Token || got.UID != c.UID || got.Region != "global" || !got.DataPolicyAgree || got.OrganizationID != "org" {
		t.Fatalf("凭据往返失败: %+v", got)
	}
	// 裸 jt- token 也接受
	if bare := QoderParseCredential("jt-123456789"); bare == nil || bare.Token != "jt-123456789" {
		t.Fatal("裸 jt- token 应可解析")
	}
	// 非法 PAT 拒绝
	if QoderParseCredential("xx") != nil {
		t.Fatal("非法凭据不应解析成功")
	}
}

func TestQoderSessionIDStable(t *testing.T) {
	c := &QoderCredential{UID: "u", MachineID: "m"}
	body := map[string]any{"messages": []any{map[string]any{"role": "user", "content": "hi"}}}
	a := qoderSessionID(c, body)
	b := qoderSessionID(c, body)
	if a == "" || a != b {
		t.Fatalf("同会话 session_id 应稳定: %q vs %q", a, b)
	}
	if len(a) != 64 {
		t.Fatalf("session_id 应为 64 位 hex（OFM 同口径），实际长度 %d: %q", len(a), a)
	}
	h := sha256.Sum256([]byte("x"))
	_ = hex.EncodeToString(h[:])
}

func TestQoderQueueMarkIfQueuedNoBlockOnOpenStream(t *testing.T) {
	pr, pw := io.Pipe()
	frame := `data:{"headers":{"Content-Type":["application/json"]},"body":"{\"code\":\"403\",\"message\":\"{\\\"code\\\":\\\"10605\\\",\\\"message\\\":\\\"{\\\\\\\"isQueued\\\\\\\":true,\\\\\\\"modelKey\\\\\\\":\\\\\\\"dfmodel\\\\\\\",\\\\\\\"queueType\\\\\\\":\\\\\\\"p2\\\\\\\",\\\\\\\"retryAfterSeconds\\\\\\\":30}\\\"}\"}","statusCodeValue":403,"statusCode":"FORBIDDEN"}\n\n`
	go func() { _, _ = pw.Write([]byte(frame)) }()
	res := &UpstreamResponse{HTTP: 200, StreamBody: pr}
	done := make(chan struct{})
	go func() { qoderQueueMarkIfQueued(res); close(done) }()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		_ = pr.Close()
		t.Fatal("流未关闭时 qoderQueueMarkIfQueued 不应阻塞（上游排队帧 553 字节后不关连接）")
	}
	if res.HTTP != 429 || res.StreamBody != nil || !UpstreamQueueSignal(res.Body).Queued {
		t.Fatalf("应识别为排队并转成 429 失败形态: http=%d queued=%v bodyLen=%d",
			res.HTTP, UpstreamQueueSignal(res.Body).Queued, len(res.Body))
	}
	_ = pw.Close()
}

func TestQoderQueueMarkIfQueuedKeepsNormalStream(t *testing.T) {
	pr, pw := io.Pipe()
	go func() {
		_, _ = pw.Write([]byte("data: {\"choices\":[{\"delta\":{\"content\":\"hi\"}}]}\n\n"))
		_ = pw.Close()
	}()
	res := &UpstreamResponse{HTTP: 200, StreamBody: pr}
	qoderQueueMarkIfQueued(res)
	if res.HTTP != 200 || res.StreamBody == nil {
		t.Fatalf("普通流不应被判成排队: http=%d stream=%v", res.HTTP, res.StreamBody != nil)
	}
	body, _ := io.ReadAll(res.StreamBody)
	if !strings.Contains(string(body), "hi") {
		t.Fatalf("普通流内容应原样保留: %q", string(body))
	}
	_ = res.StreamBody.Close()
}

func TestQoderShapeUsageAccountPools(t *testing.T) {
	doc := map[string]any{
		"displayMode": "qoder",
		"qoderUsage": map[string]any{
			"userType":   "personal_standard",
			"userQuota":  map[string]any{"total": float64(0), "used": float64(0), "remaining": float64(0), "unit": "credits"},
			"addOnQuota": map[string]any{"total": float64(100), "used": float64(0), "remaining": float64(100), "unit": "credits"},
			"dedicatedResourcePackages": []any{
				map[string]any{"name": "专用包", "total": float64(50), "remaining": float64(30), "expiresAt": float64(1790000000000)},
			},
		},
	}
	shape, ok := qoderShapeUsage(doc)
	if !ok {
		t.Fatal("qoderUsage 形状应解析成功")
	}
	if shape.Remaining == nil || *shape.Remaining != 130 {
		t.Fatalf("剩余应为各包之和 130，got=%v", shape.Remaining)
	}
	if shape.Total == nil || *shape.Total != 150 {
		t.Fatalf("总额应为各包容量之和 150，got=%v", shape.Total)
	}
	if shape.Used == nil || *shape.Used != 20 {
		t.Fatalf("已用应为 50-30=20，got=%v", shape.Used)
	}
	if len(shape.Packages) != 3 {
		t.Fatalf("应有 3 个额度包，got=%d", len(shape.Packages))
	}
	if shape.Packages[2]["name"] != "专用包" || shape.Packages[2]["end_time"] != "2026-09-21" {
		t.Fatalf("专用包明细不对: %v", shape.Packages[2])
	}
	res := qoderCreditsFromShape(shape)
	if !res.OK || res.Remain != 130 || res.Total == nil || *res.Total != 150 || len(res.Packages) != 3 {
		t.Fatalf("归一结果不对: %+v", res)
	}
}

func TestQoderShapeUsageLegacyAndEnterprise(t *testing.T) {
	legacy := map[string]any{"userQuota": map[string]any{"total": "10", "used": "4"}}
	if shape, ok := qoderShapeUsage(legacy); !ok || shape.Remaining == nil || *shape.Remaining != 6 {
		t.Fatalf("旧形状应能按 total-used 推导剩余 6: %+v ok=%v", shape, ok)
	}
	flat := map[string]any{"total": float64(200), "used": float64(50), "remaining": float64(150)}
	if shape, ok := qoderShapeUsage(flat); !ok || shape.Remaining == nil || *shape.Remaining != 150 {
		t.Fatalf("扁平形状应解析成功: %+v ok=%v", shape, ok)
	}
	ent := map[string]any{"displayMode": "enterprise"}
	if shape, ok := qoderShapeUsage(ent); ok || shape.Message == "" {
		t.Fatalf("企业账号应返回提示且不解析为数字: %+v ok=%v", shape, ok)
	}
}
