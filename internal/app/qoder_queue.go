// Qoder 排队等待（10605 / RESOURCE_LIMIT）：轮询 queue/status 放行后重发。
// 收到 10605 先窥视流首识别，再按 queueType/modelKey 轮询放行并重发。
package app

import (
	"context"
	"encoding/json"
	"log"
	"regexp"
	"strings"
	"time"
)

const (
	qoderQueueDefaultInterval = 10
	qoderQueueMaxInterval     = 30
	qoderQueueMinInterval     = 1
	// qoderQueueMaxRecoveries 单次请求最多几轮「放行→重发」
	qoderQueueMaxRecoveries = 10
	// qoderQueuePollMaxFailures 连续多少次 queue/status 轮询失败后放弃
	qoderQueuePollMaxFailures = 3
)

var (
	queueTypeRe     = regexp.MustCompile(`"queuetype"\s*:\s*"([^"]{1,64})"`)
	queueModelKeyRe = regexp.MustCompile(`"modelkey"\s*:\s*"([^"]{1,128})"`)
)

// QoderQueueMeta 排队等待需要的请求身份
type QoderQueueMeta struct {
	RequestSetID string
	ModelKey     string
	QueueType    string
}

// QoderExtractQueueMeta 从排队错误文本里取 queueType / modelKey（三层信封也解）
func QoderExtractQueueMeta(text string) QoderQueueMeta {
	low := strings.ToLower(unescapeJSONText(text))
	meta := QoderQueueMeta{}
	if m := queueTypeRe.FindStringSubmatch(low); len(m) == 2 {
		meta.QueueType = m[1]
	}
	if m := queueModelKeyRe.FindStringSubmatch(low); len(m) == 2 {
		meta.ModelKey = m[1]
	}
	return meta
}

// qoderQueuePollResult 一次 queue/status 的解析结果
type qoderQueuePollResult struct {
	IsQueued         bool
	HasIsQueued      bool
	ServiceAvailable bool
	HasAvailable     bool
	WaitTime         int
	RetryAfter       int
	QueueType        string
	ModelKey         string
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
		if s, ok := rec["modelKey"].(string); ok {
			res.ModelKey = strings.TrimSpace(s)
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

// qoderQueueInterval 本轮轮询前等待秒数（夹到区间）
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

// qoderQueuePollOnce 发一次 queue/status 请求
func (a *App) qoderQueuePollOnce(c *QoderCredential, requestSetID, requestID, sessionID, modelKey, queueType string) (qoderQueuePollResult, bool) {
	rawURL := qoderQueueStatusURL(QoderRegion(c), requestSetID, modelKey, queueType)
	headers, err := QoderCOSYHeaders(nil, rawURL, qoderCOSYInputOf(c))
	if err != nil {
		return qoderQueuePollResult{}, false
	}
	headers = append(headers,
		HeaderKV{"Accept", "application/json"},
		HeaderKV{"Accept-Encoding", "identity"},
		HeaderKV{"User-Agent", "qoder/" + QoderVersion},
		HeaderKV{"Cosy-Version", QoderCosyVersion},
		HeaderKV{"Cosy-ClientType", QoderClientType},
		HeaderKV{"Cosy-MachineOS", qoderMachineOS()},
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

// qoderQueueWaitUntil 等待排队放行（true = 已放行可重试）
func (a *App) qoderQueueWaitUntil(ctx context.Context, c *QoderCredential, requestSetID, requestID, sessionID, modelKey, queueType string, deadline time.Time) bool {
	interval := 0 // 首轮立即查询
	failures := 0
	for {
		if err := ctx.Err(); err != nil {
			log.Printf("[qoder-queue] 请求上下文已结束，停止等待: err=%v rid=%s model=%s",
				err, requestSetID, modelKey)
			return false
		}
		if time.Now().After(deadline) {
			log.Printf("[qoder-queue] 等待超过上限，停止等待: rid=%s model=%s", requestSetID, modelKey)
			return false
		}
		if interval > 0 {
			if !qoderQueueSleep(ctx, interval, deadline) {
				log.Printf("[qoder-queue] 等待被取消/超时: err=%v rid=%s model=%s",
					ctx.Err(), requestSetID, modelKey)
				return false
			}
		}
		st, ok := a.qoderQueuePollOnce(c, requestSetID, requestID, sessionID, modelKey, queueType)
		if !ok {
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
			// 放行后仍按 retryAfterSeconds 再等一次（线上实测 ready 响应带 2 秒）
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

// qoderQueueSleep 睡 sec 秒（夹到距 deadline 的剩余时间）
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
