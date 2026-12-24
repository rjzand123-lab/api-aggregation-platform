// Qoder 排队重发与 lease 释放（protocol=qoder）。
// 重发复用 request_set_id / session_id / business，只换 request_id 与 chat_record_id；
// 结束后 best-effort 调 ask/finish 释放 lease。
package app

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log"
	"net/http"
	"strings"
	"time"
)

// qoderSentIdentity 从已发出的请求体还原出的任务身份
type qoderSentIdentity struct {
	RequestSetID string
	RequestID    string
	SessionID    string
	ModelKey     string
	Payload      map[string]any
}

// qoderParseSentPayload 解码 Encode=1 请求体并取任务身份；失败返回 nil
func qoderParseSentPayload(up *UpstreamRequest, fallbackModel string) *qoderSentIdentity {
	m := qoderDecodeSent(up)
	if m == nil {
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

// qoderRebuildRetry 复用同一轮任务身份重发：只换 request_id / chat_record_id，
// 并把 business.stage 从 start 切到 processing（与插件 host.mjs 同口径：
// request_set_id 不变时重发仍是「继续原任务」；继续发 start 会被上游当成
// 新任务重新排进 10605 队列），request_set_id / session_id / business.begin_at 不变，
// 并重新 Encode=1 与 COSY 签名。
func qoderRebuildRetry(src map[string]any, c *QoderCredential, sent *qoderSentIdentity, up *UpstreamRequest) (*UpstreamRequest, error) {
	p := copyMap(sent.Payload)
	newID := QoderUUID4()
	p["request_id"] = newID
	p["chat_record_id"] = newID
	if biz, ok := p["business"].(map[string]any); ok {
		nb := copyMap(biz)
		nb["stage"] = "processing"
		p["business"] = nb
	}
	raw, err := json.Marshal(p)
	if err != nil {
		return nil, err
	}
	encoded := []byte(QoderObjectEncode(string(raw)))
	headers, err := QoderCOSYHeaders(encoded, up.URL, qoderCOSYInputOf(c))
	if err != nil {
		return nil, err
	}
	headers = append(headers,
		HeaderKV{"Content-Type", "application/json"},
		HeaderKV{"Accept", "text/event-stream"},
		HeaderKV{"User-Agent", "qoder/" + QoderVersion},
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

// qoderQueueRetry 排队（10605）时按插件规则等待放行后重发
func (a *App) qoderQueueRetry(ctx context.Context, src map[string]any, keyPlain string,
	body map[string]any, stream bool, up *UpstreamRequest, res *UpstreamResponse) (*UpstreamResponse, *UpstreamRequest, bool) {

	if res == nil || res.Err != nil {
		return res, up, false
	}
	// Qoder 的 10605 排队是「HTTP 200 + 流内错误信封帧」，不是 HTTP 403
	qoderQueueMarkIfQueued(res)
	if res.HTTP >= 200 && res.HTTP < 300 {
		return res, up, false
	}
	queued := UpstreamQueueSignal(res.Body).Queued
	log.Printf("[qoder-queue] 进入排队重试判定: http=%d queued=%v bodyLen=%d body=%.160s",
		res.HTTP, queued, len(res.Body), string(res.Body))
	if !queued {
		return res, up, false
	}
	c := a.QoderResolveCredential(keyPlain, intOf(src, "_key_id"))
	if c == nil {
		log.Printf("[qoder-queue] 凭据不可用，跳过重试")
		return res, up, false
	}
	sent := qoderParseSentPayload(up, strOf(body, "model"))
	if sent == nil {
		log.Printf("[qoder-queue] 无法从请求体还原 request_set_id，跳过重试")
		return res, up, false
	}
	setID := sent.RequestSetID
	maxWait := a.qoderQueueMaxWaitSeconds()
	deadline := time.Now().Add(time.Duration(maxWait) * time.Second)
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
			log.Printf("[qoder-queue] 等待放行失败/超时: attempt=%d set=%s", i+1, setID)
			go a.qoderQueueRelease(curUp, c, sent.ModelKey)
			return curRes, curUp, retried
		}
		up2, err := qoderRebuildRetry(src, c, sent, curUp)
		if err != nil {
			log.Printf("[qoder-queue] 重建请求失败: attempt=%d err=%v", i+1, err)
			go a.qoderQueueRelease(curUp, c, sent.ModelKey)
			return curRes, curUp, retried
		}
		r2 := a.ForwardOnceCtx(ctx, src, up2, stream)
		qoderQueueMarkIfQueued(r2)
		curRes, curUp = r2, up2
		retried = true
		log.Printf("[qoder-queue] 重发结果: attempt=%d http=%d err=%v bodyLen=%d body=%.160s",
			i+1, r2.HTTP, r2.Err, len(r2.Body), string(r2.Body))
		if r2.Err != nil || (r2.HTTP >= 200 && r2.HTTP < 300) || !UpstreamQueueSignal(r2.Body).Queued {
			// 成功时不能立刻 ask/finish：此时流式响应还在读取中，提前结束会把
			// 正在生成的任务收尾掉（插件也不在成功路径调用 finish）。
			if r2.Err != nil || !(r2.HTTP >= 200 && r2.HTTP < 300) {
				go a.qoderQueueRelease(curUp, c, sent.ModelKey)
			}
			return r2, up2, true
		}
	}
	go a.qoderQueueRelease(curUp, c, sent.ModelKey)
	return curRes, curUp, retried
}

// qoderQueueRelease best-effort 调 ask/finish 释放排队 lease
func (a *App) qoderQueueRelease(up *UpstreamRequest, c *QoderCredential, modelKey string) {
	if c == nil || modelKey == "" {
		return
	}
	sent := qoderParseSentPayload(up, modelKey)
	if sent == nil {
		return
	}
	url := qoderGatewayBase(QoderRegion(c)) + QoderQueueFinishPath
	payload := map[string]any{
		"model_key":      modelKey,
		"request_set_id": sent.RequestSetID,
		"user_id":        strings.TrimSpace(c.UID),
		"time_consumed":  0,
	}
	pb, _ := json.Marshal(payload)
	body := string(pb)
	headers, err := QoderCOSYHeaders([]byte(body), url, qoderCOSYInputOf(c))
	if err != nil {
		return
	}
	headers = append(headers,
		HeaderKV{"Content-Type", "application/json"},
		HeaderKV{"Accept", "application/json"},
		HeaderKV{"User-Agent", "qoder/" + QoderVersion},
		HeaderKV{"X-Request-Id", QoderUUID4()},
	)
	res := a.probeHTTP("POST", url, headers, []byte(body), 5*time.Second)
	if res.Err != nil || res.HTTP < 200 || res.HTTP >= 300 {
		log.Printf("[qoder-queue] 释放 lease 失败（忽略，服务端 TTL 兜底）: http=%d err=%v", res.HTTP, res.Err)
	}
}

// qoderQueueMarkIfQueued 识别「HTTP 200 + 流内 10605 错误信封帧」的排队响应。
// Qoder 排队帧仅 553 字节且上游发完不关连接，不能 ReadAll 等 EOF/4096；
// 边读边判，命中排队立即停，否则把已读字节拼回流（最多读 4KB）。
func qoderQueueMarkIfQueued(res *UpstreamResponse) {
	if res == nil || res.StreamBody == nil {
		return
	}
	if res.HTTP < 200 || res.HTTP >= 300 {
		return
	}
	head := make([]byte, 0, 512)
	buf := make([]byte, 512)
	for len(head) < 4096 {
		n, err := res.StreamBody.Read(buf)
		if n > 0 {
			head = append(head, buf[:n]...)
			if UpstreamQueueSignal(head).Queued || qoderFrameIsQueueError(head) {
				break
			}
			// 正常流读到首个完整 SSE 事件即停，不缓冲到 4KB 再放行首包
			if bytes.Contains(head, []byte("\n\n")) &&
				(bytes.Contains(head, []byte("data:")) || bytes.Contains(head, []byte("event:"))) {
				break
			}
		}
		if err != nil {
			break
		}
	}
	if len(head) == 0 {
		return
	}
	res.StreamBody = &prefixedReadCloser{prefix: bytes.NewReader(head), rc: res.StreamBody}
	if !UpstreamQueueSignal(head).Queued && !qoderFrameIsQueueError(head) {
		return
	}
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

// prefixedReadCloser 把已读的头部字节拼回流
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

// qoderNum 宽松取数字：数字或数字串都认
func qoderNum(v any) (float64, bool) {
	if f, ok := toFloat(v); ok {
		return f, true
	}
	if s, ok := v.(string); ok {
		s = strings.TrimSpace(s)
		if s == "" {
			return 0, false
		}
		if f, ok := toFloat(parseFloatLoose(s)); ok {
			return f, true
		}
	}
	return 0, false
}

// QoderQueueMaxWaitKey 设置键：单次请求排队等待上限（秒）
const QoderQueueMaxWaitKey = "queue_max_wait"

// qoderQueueMaxWaitSeconds 排队等待上限（秒）：读设置，缺省 600，夹到 30..3600
func (a *App) qoderQueueMaxWaitSeconds() int {
	sec := a.SettingInt(QoderQueueMaxWaitKey, 600)
	if sec < 30 {
		sec = 30
	}
	if sec > 3600 {
		sec = 3600
	}
	return sec
}

var _ = http.MethodGet
