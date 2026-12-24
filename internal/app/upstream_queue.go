// 上游「排队中」信号的识别与冷却（Qoder 10605 / RESOURCE_LIMIT 这类）。
//
// 这类响应外层只报 403，真实原因（isQueued / retryAfterSeconds）套在多层
// 字符串 JSON 里。只看外层码会判成「凭据失效」锁源 30 分钟，而真实语义是
// 「本次请求没被执行，等 N 秒再来」。识别后按 N 秒冷却该账号即可。
package app

import (
	"log"
	"regexp"
	"strconv"
	"strings"
)

// QueueSignal 上游排队信号
type QueueSignal struct {
	Queued     bool
	RetryAfter int // 上游要求的等待秒数（0 = 上游没给）
}

const (
	// queueDefaultWait 上游只说排队、没给秒数时的默认等待
	queueDefaultWait = 30
	// queueMaxWait 秒数上限：防止上游回离谱值把账号锁太久
	queueMaxWait = 600
	// queueScanMax 参与扫描的字节上限：错误体都很短，超出的不解析
	queueScanMax = 16384
)

var (
	queueRetryRe = regexp.MustCompile(`(?i)"retryafterseconds"\s*:\s*(\d{1,6})`)
	queueWaitRe  = regexp.MustCompile(`(?i)"waittime"\s*:\s*(\d{1,6})`)
)

// unescapeJSONText 逐层还原被转义成字符串的 JSON（最多 3 层）
//
// Qoder 的错误正文是三层字符串信封，不还原就一个关键词都搜不到。
func unescapeJSONText(s string) string {
	for i := 0; i < 3; i++ {
		next := strings.ReplaceAll(s, "\\\"", "\"")
		next = strings.ReplaceAll(next, "\\\\", "\\")
		if next == s {
			break
		}
		s = next
	}
	return s
}

// UpstreamQueueSignal 从上游文本里识别排队信号（多段文本任意一段命中即算）
//
// 判据是 isQueued:true / RESOURCE_LIMIT / 业务码 10605，宁可漏判也不误判——
// 误判会把正常账号冤枉冷却。
func UpstreamQueueSignal(texts ...[]byte) QueueSignal {
	sig := QueueSignal{}
	for _, raw := range texts {
		if len(raw) == 0 {
			continue
		}
		if len(raw) > queueScanMax {
			raw = raw[:queueScanMax]
		}
		low := strings.ToLower(unescapeJSONText(string(raw)))
		if !strings.Contains(low, "\"isqueued\":true") &&
			!strings.Contains(low, "resource_limit") &&
			!strings.Contains(low, "10605") {
			continue
		}
		sig.Queued = true
		if sig.RetryAfter <= 0 {
			sig.RetryAfter = firstSeconds(low, queueRetryRe)
		}
		if sig.RetryAfter <= 0 {
			sig.RetryAfter = firstSeconds(low, queueWaitRe)
		}
	}
	return sig
}

// firstSeconds 取第一个正则捕获的秒数（取不到返回 0）
func firstSeconds(s string, re *regexp.Regexp) int {
	m := re.FindStringSubmatch(s)
	if len(m) != 2 {
		return 0
	}
	n, err := strconv.Atoi(m[1])
	if err != nil || n < 0 {
		return 0
	}
	return n
}

// QueueRetrySeconds 排队该等多久（0 或超限时夹到合理区间）
func QueueRetrySeconds(sig QueueSignal) int {
	sec := sig.RetryAfter
	if sec <= 0 {
		sec = queueDefaultWait
	}
	if sec > queueMaxWait {
		sec = queueMaxWait
	}
	return sec
}

// QueueCooldownMark 排队时给该账号记短冷却
//
// 必须冷却：上游明说「N 秒后再来」，不冷却就会立刻用同一账号再排一次队；
// 冷却后下一轮自然换到同源其它账号。
func (a *App) QueueCooldownMark(src map[string]any, keyID, sec int) int {
	if a == nil || keyID <= 0 || sec <= 0 {
		return 0
	}
	got := a.KeyCooldownMark(keyID, &sec)
	log.Printf("上游排队：key=%d src=%d 冷却 %ds（上游要求等待，不是凭据失效）",
		keyID, intOf(src, "id"), got)
	DebugEmit("WARN", "gateway", "queue_cooldown",
		"上游排队：key="+strconv.Itoa(keyID)+" src="+strconv.Itoa(intOf(src, "id"))+
			" 冷却 "+strconv.Itoa(got)+"s（上游要求等待，不是凭据失效）", "")
	return got
}

// QueueCooldownFromFailure 按失败文本补记排队冷却
//
// 用于流式收尾：上游把排队放在「200 + 流内错误帧」里，failover 层当时只看到
// 200，账号从未被冷却，同一会话会连续撞同一把账号。
func (a *App) QueueCooldownFromFailure(src, sk map[string]any, text string) int {
	if a == nil || sk == nil || text == "" {
		return 0
	}
	sig := UpstreamQueueSignal([]byte(text))
	if !sig.Queued {
		return 0
	}
	keyID := intOf(sk, "id")
	if keyID <= 0 {
		return 0
	}
	if rem := a.KeyCooldownRemaining(keyID); rem > 0 {
		return rem
	}
	return a.QueueCooldownMark(src, keyID, QueueRetrySeconds(sig))
}
