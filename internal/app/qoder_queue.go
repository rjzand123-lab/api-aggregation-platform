// Qoder 排队等待（10605 / RESOURCE_LIMIT）：轮询 queue/status 直到放行再重试。
//
// 对齐官方插件 dsh-provider-qoder：收到 10605 后不把 429 甩给客户端，而是
// GET /algo/api/v2/service/ask/queue/status 查询 isQueued/serviceAvailable，
// 放行后用同一 request_set_id、新 request_id 重发请求。
package app

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log"
	"net/url"
	"regexp"
	"strings"
	"time"
)

// qoderQueueBaseOverride 测试用：覆盖排队状态查询的网关基址（生产为空）。
var qoderQueueBaseOverride = ""

const (
	qoderQueueStatusPath      = "/algo/api/v2/service/ask/queue/status"
	qoderQueueDefaultInterval = 10
	qoderQueueMaxInterval     = 30
	qoderQueueMinInterval     = 1
	// qoderQueueMaxRecoveries 单次请求最多经历几轮「排队放行→重发」
	// （对齐官方插件 ModelQueue.recoveries 上限 10）。
	qoderQueueMaxRecoveries = 10
	// qoderQueuePollMaxFailures 连续多少次 queue/status 轮询失败后放弃
	// （对齐官方插件：3 次连续失败即抛 QODER_QUEUE_FAILED）。
	qoderQueuePollMaxFailures = 3
)

var (
	queueTypeRe     = regexp.MustCompile(`"queuetype"\s*:\s*"([^"]{1,64})"`)
	queueModelKeyRe = regexp.MustCompile(`"modelkey"\s*:\s*"([^"]{1,128})"`)
)

// qoderQueuePollResult 一次 queue/status 的解析结果
type qoderQueuePollResult struct {
	IsQueued         bool
	HasIsQueued      bool
	ServiceAvailable bool
	HasAvailable     bool
	WaitTime         int
	RetryAfter       int
	QueueType        string
}

// qoderQueueStatusURL 构造排队状态查询 URL
func qoderQueueStatusURL(region, requestSetID, modelKey, queueType string) string {
	q := url.Values{}
	q.Set("requestSetId", requestSetID)
	q.Set("modelKey", modelKey)
	if queueType != "" {
		q.Set("queueType", queueType)
	}
	base := qoderGatewayBase(region)
	if qoderQueueBaseOverride != "" {
		base = qoderQueueBaseOverride
	}
	return base + qoderQueueStatusPath + "?" + q.Encode()
}

// qoderQueueParseStatus 从 queue/status 响应体解析排队状态（兼容数组/对象壳）
func qoderQueueParseStatus(body []byte) (qoderQueuePollResult, bool) {
	var raw any
	if json.Unmarshal(body, &raw) != nil {
		return qoderQueuePollResult{}, false
	}
	for _, rec := range qoderQueueRecords(raw) {
		res := qoderQueuePollResult{}
		if v, ok := rec["isQueued"].(bool); ok {
			res.IsQueued, res.HasIsQueued = v, true
		}
		if v, ok := rec["serviceAvailable"].(bool); ok {
			res.ServiceAvailable, res.HasAvailable = v, true
		}
		if n, ok := qoderNum(rec["waitTime"]); ok {
			res.WaitTime = int(n)
		}
		if n, ok := qoderNum(rec["retryAfterSeconds"]); ok {
			res.RetryAfter = int(n)
		}
		if s, ok := rec["queueType"].(string); ok {
			res.QueueType = strings.TrimSpace(s)
		}
		if res.HasIsQueued || res.HasAvailable {
			return res, true
		}
	}
	return qoderQueuePollResult{}, false
}

// qoderQueueRecords 展开响应体里的候选记录（数组/对象/嵌套都兼容）
func qoderQueueRecords(raw any) []map[string]any {
	out := make([]map[string]any, 0, 4)
	var walk func(v any, depth int)
	walk = func(v any, depth int) {
		if depth > 4 || v == nil {
			return
		}
		switch x := v.(type) {
		case []any:
			for _, item := range x {
				walk(item, depth+1)
			}
		case map[string]any:
			if _, ok := x["isQueued"]; ok {
				out = append(out, x)
				return
			}
			if _, ok := x["serviceAvailable"]; ok {
				out = append(out, x)
				return
			}
			for _, key := range []string{"data", "result", "body", "queue"} {
				if inner, ok := x[key]; ok {
					walk(inner, depth+1)
				}
			}
		}
	}
	walk(raw, 0)
	return out
}

// qoderQueueInterval 本轮轮询前等待的秒数（上游给的 retryAfter/waitTime，夹到区间）
func qoderQueueInterval(res qoderQueuePollResult) int {
	sec := res.RetryAfter
	if sec <= 0 {
		sec = res.WaitTime
	}
	if sec <= 0 {
		sec = qoderQueueDefaultInterval
	}
	if sec < qoderQueueMinInterval {
		sec = qoderQueueMinInterval
	}
	if sec > qoderQueueMaxInterval {
		sec = qoderQueueMaxInterval
	}
	return sec
}

// qoderQueuePollOnce 发一次 queue/status 请求。
// requestSetID 必须是原始请求的 request_set_id；requestID/sessionID 只用于请求头，
// 与官方插件一致（轮询与排队重试共享同一 session，X-Request-Id 为当前请求 id）。
func (a *App) qoderQueuePollOnce(c *QoderCredential, requestSetID, requestID, sessionID, modelKey, queueType string) (qoderQueuePollResult, bool) {
	rawURL := qoderQueueStatusURL(QoderRegion(c), requestSetID, modelKey, queueType)
	headers, err := QoderCosyHeaders(nil, rawURL, c)
	if err != nil {
		return qoderQueuePollResult{}, false
	}
	headers = append(headers,
		HeaderKV{"Accept", "application/json"},
		HeaderKV{"Accept-Encoding", "identity"},
		HeaderKV{"User-Agent", "qoder/" + QoderCosyVersion},
		HeaderKV{"Cosy-Version", QoderCosyVersion},
		HeaderKV{"Cosy-ClientType", QoderCosyClientType},
		HeaderKV{"Cosy-MachineOS", QoderMachineOS()},
	)
	if requestID != "" {
		headers = append(headers, HeaderKV{"X-Request-Id", requestID})
	}
	if sessionID != "" {
		headers = append(headers, HeaderKV{"X-Session-ID", sessionID})
	}
	res := a.probeHTTP("GET", rawURL, headers, nil, 30*time.Second)
	if res.Err != nil || res.HTTP < 200 || res.HTTP >= 300 {
		log.Printf("[qoder-queue] queue/status 请求失败: err=%v http=%d body=%.160s",
			res.Err, res.HTTP, string(res.Body))
		return qoderQueuePollResult{}, false
	}
	st, ok := qoderQueueParseStatus(res.Body)
	if !ok {
		log.Printf("[qoder-queue] queue/status 无法解析: http=%d body=%.160s",
			res.HTTP, string(res.Body))
	}
	return st, ok
}

// qoderQueueWait 等待排队放行（true = 已放行可重试）
func (a *App) qoderQueueWait(ctx context.Context, c *QoderCredential, requestSetID, requestID, sessionID, modelKey, queueType string) bool {
	deadline := time.Now().Add(time.Duration(a.queueMaxWaitFor()) * time.Second)
	return a.qoderQueueWaitUntil(ctx, c, requestSetID, requestID, sessionID, modelKey, queueType, deadline)
}

// qoderQueueWaitUntil 同 qoderQueueWait，但由调用方给总等待截止时间
// （重试循环多轮共用同一份 queue_max_wait 预算）。
func (a *App) qoderQueueWaitUntil(ctx context.Context, c *QoderCredential, requestSetID, requestID, sessionID, modelKey, queueType string, deadline time.Time) bool {
	interval := 0 // 首轮立即查询，之后按上游给的秒数等待
	failures := 0
	for {
		if ctx.Err() != nil || time.Now().After(deadline) {
			return false
		}
		if interval > 0 {
			if !qoderQueueSleep(ctx, interval, deadline) {
				return false
			}
		}
		st, ok := a.qoderQueuePollOnce(c, requestSetID, requestID, sessionID, modelKey, queueType)
		if !ok {
			// 轮询失败不能零间隔忙等：连续 3 次失败放弃，否则按默认间隔退避。
			failures++
			log.Printf("[qoder-queue] 轮询失败: failures=%d rid=%s model=%s queueType=%s",
				failures, requestSetID, modelKey, queueType)
			if failures >= qoderQueuePollMaxFailures {
				return false
			}
			interval = qoderQueueDefaultInterval
			continue
		}
		failures = 0
		log.Printf("[qoder-queue] status: isQueued=%v serviceAvailable=%v wait=%d retryAfter=%d queueType=%s",
			st.IsQueued, st.ServiceAvailable, st.WaitTime, st.RetryAfter, st.QueueType)
		if st.HasIsQueued && !st.IsQueued && (!st.HasAvailable || st.ServiceAvailable) {
			// 官方插件在「已放行」状态下仍会按 retryAfterSeconds 再等一次
			// （线上实测 ready 响应带 retryAfterSeconds:2），不等就重发会再次 10605。
			if st.RetryAfter > 0 && !qoderQueueSleep(ctx, qoderQueueInterval(st), deadline) {
				log.Printf("[qoder-queue] 放行后等待被取消/超时: rid=%s retryAfter=%d", requestSetID, st.RetryAfter)
				return false
			}
			log.Printf("[qoder-queue] 已放行，可重发: rid=%s model=%s", requestSetID, modelKey)
			return true
		}
		if st.HasIsQueued || st.HasAvailable {
			interval = qoderQueueInterval(st)
		}
	}
}

// qoderQueueSleep 睡 sec 秒（夹到距 deadline 的剩余时间）；ctx 取消或超时返回 false
func qoderQueueSleep(ctx context.Context, sec int, deadline time.Time) bool {
	wait := time.Duration(sec) * time.Second
	if remain := time.Until(deadline); remain <= 0 {
		return false
	} else if wait > remain {
		wait = remain
	}
	t := time.NewTimer(wait)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return true
	}
}

// qoderSentIdentity 是从「真正发出去的请求体」里还原出的 Qoder 任务身份。
// 排队恢复必须复用其中的 request_set_id / session_id / business 元数据，
// 只替换 request_id 与 chat_record_id（与官方插件 streamQoderChat 的重试一致）。
type qoderSentIdentity struct {
	RequestSetID string
	RequestID    string
	SessionID    string
	ModelKey     string
	Payload      map[string]any
}

// qoderParseSentPayload 解码 Encode=1 请求体并取出任务身份；失败返回 nil。
func qoderParseSentPayload(up *UpstreamRequest, fallbackModel string) *qoderSentIdentity {
	if up == nil || len(up.Payload) == 0 {
		return nil
	}
	plain, ok := QoderDecodeBody(string(up.Payload))
	if !ok {
		return nil
	}
	var m map[string]any
	if json.Unmarshal([]byte(plain), &m) != nil || m == nil {
		return nil
	}
	id := &qoderSentIdentity{
		RequestSetID: strings.TrimSpace(strOf(m, "request_set_id")),
		RequestID:    strings.TrimSpace(strOf(m, "request_id")),
		SessionID:    strings.TrimSpace(strOf(m, "session_id")),
		Payload:      m,
	}
	if mc, ok := m["model_config"].(map[string]any); ok {
		id.ModelKey = strings.TrimSpace(strOf(mc, "key"))
	}
	if id.ModelKey == "" {
		id.ModelKey = strings.TrimSpace(fallbackModel)
	}
	if id.RequestSetID == "" {
		return nil
	}
	return id
}

// qoderRebuildRetry 原样复用已发出的 payload，只换 request_id / chat_record_id，
// 并重新做 Encode=1 与 COSY 签名。request_set_id、session_id、business.id /
// begin_at / stage 全部保持不变。
func qoderRebuildRetry(src map[string]any, c *QoderCredential, sent *qoderSentIdentity, up *UpstreamRequest) (*UpstreamRequest, error) {
	p := copyMap(sent.Payload)
	newID := QoderUUID4()
	p["request_id"] = newID
	p["chat_record_id"] = newID
	raw, err := json.Marshal(p)
	if err != nil {
		return nil, err
	}
	encoded := []byte(QoderEncodeBody(string(raw)))
	headers, err := QoderCosyHeaders(encoded, up.URL, c)
	if err != nil {
		return nil, err
	}
	headers = append(headers,
		HeaderKV{"Content-Type", "application/json"},
		HeaderKV{"Accept", "text/event-stream"},
		HeaderKV{"User-Agent", "qoder/" + QoderCosyVersion},
		HeaderKV{"Cache-Control", "no-cache"},
		HeaderKV{"Connection", "keep-alive"},
		HeaderKV{"Accept-Encoding", "identity"},
		HeaderKV{"X-Model-Key", sent.ModelKey},
		HeaderKV{"X-Model-Source", "system"},
		HeaderKV{"X-Request-Id", newID},
		HeaderKV{"X-Session-ID", sent.SessionID},
	)
	headers = mergeExtraHeaders(headers, strOf(src, "extra_headers"))
	sent.RequestID = newID
	sent.Payload = p
	return &UpstreamRequest{URL: up.URL, Headers: headers, Payload: encoded}, nil
}

// qoderQueueRetry 排队（10605）时按官方插件规则等待放行后重发：
// 用 payload 的 request_set_id 轮询，保持 turn 身份，只换 request_id / chat_record_id。
func (a *App) qoderQueueRetry(ctx context.Context, src map[string]any, keyPlain string,
	body map[string]any, stream bool, up *UpstreamRequest, res *UpstreamResponse) (*UpstreamResponse, *UpstreamRequest, bool) {

	if res == nil || res.Err != nil {
		return res, up, false
	}
	// Qoder 的 10605 排队是「HTTP 200 + 流内错误信封帧」，不是 HTTP 403：
	// 先用首帧判别并转成失败形态，否则这里的 2xx 短路永远进不去重试。
	qoderQueueMarkIfQueued(res)
	if res.HTTP >= 200 && res.HTTP < 300 {
		return res, up, false
	}
	queued := UpstreamQueueSignal(res.Body).Queued
	log.Printf("[qoder-queue] 进入排队重试判定: key=%d http=%d queued=%v bodyLen=%d body=%.160s",
		intOf(src, "_key_id"), res.HTTP, queued, len(res.Body), string(res.Body))
	if !queued {
		return res, up, false
	}
	c := a.QoderResolveCredential(keyPlain, intOf(src, "_key_id"))
	if c == nil {
		log.Printf("[qoder-queue] 凭据不可用，跳过重试: key=%d", intOf(src, "_key_id"))
		return res, up, false
	}
	sent := qoderParseSentPayload(up, strOf(body, "model"))
	if sent == nil {
		log.Printf("[qoder-queue] 无法从请求体还原 request_set_id，跳过重试: key=%d", intOf(src, "_key_id"))
		return res, up, false
	}
	setID := sent.RequestSetID
	deadline := time.Now().Add(time.Duration(a.queueMaxWaitFor()) * time.Second)
	log.Printf("[qoder-queue] 开始等待放行: key=%d set=%s rid=%s sid=%s maxWait=%ds maxRecoveries=%d",
		intOf(src, "_key_id"), setID, sent.RequestID, sent.SessionID, a.queueMaxWaitFor(), qoderQueueMaxRecoveries)
	curRes, curUp := res, up
	retried := false
	for i := 0; i < qoderQueueMaxRecoveries; i++ {
		meta := QoderExtractQueueMeta(string(curRes.Body))
		queueModel := meta.ModelKey
		if queueModel == "" {
			queueModel = sent.ModelKey
		}
		if queueModel == "" {
			queueModel = strings.TrimSpace(strOf(body, "model"))
		}
		if !a.qoderQueueWaitUntil(ctx, c, setID, sent.RequestID, sent.SessionID, queueModel, meta.QueueType, deadline) {
			log.Printf("[qoder-queue] 等待放行失败/超时: attempt=%d set=%s rid=%s model=%s queueType=%s",
				i+1, setID, sent.RequestID, queueModel, meta.QueueType)
			DebugEmit("WARN", "gateway", "qoder_queue",
				"Qoder 排队等待放行失败/超时: set="+setID+" model="+queueModel, string(curRes.Body))
			return curRes, curUp, retried
		}
		up2, err := qoderRebuildRetry(src, c, sent, curUp)
		if err != nil {
			log.Printf("[qoder-queue] 重建请求失败: attempt=%d err=%v", i+1, err)
			return curRes, curUp, retried
		}
		r2 := a.ForwardOnceCtx(ctx, src, up2, stream)
		// 重发也可能拿到「200 + 流内排队帧」：先做同样的首帧判别再决定是否继续。
		qoderQueueMarkIfQueued(r2)
		curRes, curUp = r2, up2
		retried = true
		log.Printf("[qoder-queue] 重发结果: attempt=%d http=%d err=%v queued=%v bodyLen=%d body=%.160s",
			i+1, r2.HTTP, r2.Err, UpstreamQueueSignal(r2.Body).Queued, len(r2.Body), string(r2.Body))
		if r2.Err != nil || (r2.HTTP >= 200 && r2.HTTP < 300) ||
			!UpstreamQueueSignal(r2.Body).Queued {
			return r2, up2, true
		}
	}
	log.Printf("[qoder-queue] 达到恢复上限仍未放行: set=%s rid=%s", setID, sent.RequestID)
	DebugEmit("WARN", "gateway", "qoder_queue",
		"Qoder 排队达到恢复上限仍未放行: set="+setID, string(curRes.Body))
	return curRes, curUp, retried
}

// headerValue 取请求头值（大小写不敏感）
func headerValue(headers []HeaderKV, name string) string {
	for _, h := range headers {
		if strings.EqualFold(h.Name, name) {
			return h.Value
		}
	}
	return ""
}

// qoderQueueMarkIfQueued 识别「HTTP 200 + 流内 10605 错误信封帧」的排队响应。
// Qoder 的排队不是 HTTP 403：上游先回 200，再在 SSE 帧里用 statusCodeValue=403
// 的信封报 10605/isQueued。attempt 层看到 200 就短路，排队重试永远进不去；
// 这里在流开头窥视前若干字节，命中就关流并改写成 429 失败形态，未命中则原样回填。
func qoderQueueMarkIfQueued(res *UpstreamResponse) {
	if res == nil || res.StreamBody == nil {
		return
	}
	if res.HTTP < 200 || res.HTTP >= 300 {
		return
	}
	head, _ := io.ReadAll(io.LimitReader(res.StreamBody, 4096))
	if len(head) == 0 {
		return
	}
	// 窥视完把流拼回去：非排队时调用方还要继续读整条流。
	res.StreamBody = &prefixedReadCloser{
		prefix: bytes.NewReader(head),
		rc:     res.StreamBody,
	}
	if !UpstreamQueueSignal(head).Queued && !qoderFrameIsQueueError(head) {
		return
	}
	// 命中排队：关流并转成「失败」形态（保留原文供后续解析 retryAfter/queueType）。
	_ = res.StreamBody.Close()
	res.StreamBody = nil
	res.Body = head
	res.HTTP = 429
	res.Err = nil
}

// qoderFrameIsQueueError 判断流首段里是否出现排队类错误信封帧
func qoderFrameIsQueueError(head []byte) bool {
	s := string(head)
	if !strings.Contains(s, "statusCodeValue") {
		return false
	}
	return strings.Contains(s, "10605") || strings.Contains(s, "isQueued") ||
		strings.Contains(s, "RESOURCE_LIMIT")
}

// prefixedReadCloser 把已读取的头部字节拼回流（窥视后不影响调用方继续读）
type prefixedReadCloser struct {
	prefix *bytes.Reader
	rc     io.ReadCloser
}

func (p *prefixedReadCloser) Read(b []byte) (int, error) {
	if p.prefix.Len() > 0 {
		return p.prefix.Read(b)
	}
	return p.rc.Read(b)
}

func (p *prefixedReadCloser) Close() error { return p.rc.Close() }
