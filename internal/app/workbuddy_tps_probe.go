// WorkBuddy 模型测速（TPS）与可用性探针。
// 参考 dsh-connect-workbuddy：探针发 max_tokens=1 的真实规模输入；测速按流式输出速度取中位数。
package app

import (
	"encoding/json"
	"math"
	"net/http"
	"sort"
	"strings"
	"time"
)

// WorkBuddyProbeResult 一次可用性探针结果（简化插件 outcome 词汇）
type WorkBuddyProbeResult struct {
	Model   string `json:"model"`
	OK      bool   `json:"ok"`
	Outcome string `json:"outcome"` // ok / unavailable / failed
	Status  int    `json:"status,omitempty"`
	Elapsed int    `json:"elapsed_ms,omitempty"`
	Message string `json:"message,omitempty"`
}

// workbuddyProbeMessages 探针请求的固定消息（system 开头，国际版必需；不含用户内容）
func workbuddyProbeMessages() []map[string]any {
	return []map[string]any{
		{"role": "system", "content": "You are a helpful assistant."},
		{"role": "user", "content": "ping"},
	}
}

// WorkBuddyProbeModel 对某模型发一次最小请求，判断当前是否可用。
// 2xx 且不是错误信封视为可用；其余带回状态码与上游消息摘要。
func (a *App) WorkBuddyProbeModel(cred *WorkBuddyCred, model string) WorkBuddyProbeResult {
	if cred == nil {
		return WorkBuddyProbeResult{Model: model, Outcome: "failed", Message: "凭据无法解析"}
	}
	base := WorkBuddyChatBase(cred.Domain)
	maxTok := workbuddyProbeMaxTokensCN
	if WorkBuddyRegion(cred.Domain) == "global" {
		maxTok = workbuddyProbeMaxTokensIntl
	}
	body, _ := json.Marshal(map[string]any{
		"model": model, "stream": true, "messages": workbuddyProbeMessages(), "max_tokens": maxTok,
	})
	start := time.Now()
	res := a.probeHTTP(http.MethodPost, base+"/v2/chat/completions", a.WorkBuddyHeaders(cred, ""), body, workbuddyProbeTimeout*time.Second)
	out := WorkBuddyProbeResult{Model: model, Elapsed: int(time.Since(start).Milliseconds())}
	if res.Err != nil {
		out.Outcome = "unavailable"
		out.Message = res.Err.Error()
		return out
	}
	out.Status = res.HTTP
	out.OK = workbuddyProbeAccepted(res.HTTP, string(res.Body))
	if out.OK {
		out.Outcome = "ok"
		return out
	}
	out.Outcome = "failed"
	out.Message = truncateWorkBuddyText(string(res.Body), 160)
	if res.HTTP == 0 || res.HTTP >= 500 {
		out.Outcome = "unavailable"
	}
	return out
}

// WorkBuddyTpsResult 一次输出速度测速结果（只回报真实测到的数量，不编造）
type WorkBuddyTpsResult struct {
	Model        string  `json:"model"`
	OK           bool    `json:"ok"`
	TokensPerSec *int    `json:"tokens_per_second,omitempty"`
	OutputTokens int     `json:"output_tokens,omitempty"`
	Samples      int     `json:"samples"`
	Message      string  `json:"message,omitempty"`
}

// workbuddyTpsBody 测速请求：让模型连续输出一段较长文本。
func workbuddyTpsBody(model string) []byte {
	body, _ := json.Marshal(map[string]any{
		"model": model, "stream": true, "max_tokens": 256,
		"messages": []map[string]any{
			{"role": "system", "content": "You are a throughput benchmark. Output a long, uninterrupted sequence of short words separated by spaces. No preamble, no explanation, no code block."},
			{"role": "user", "content": "List the numbers from 1 to 400 in words, separated by single spaces."},
		},
	})
	return body
}

// WorkBuddyMeasureTps 对某模型测输出速度（3 次取中位数，失败不抛错）。
func (a *App) WorkBuddyMeasureTps(cred *WorkBuddyCred, model string) WorkBuddyTpsResult {
	out := WorkBuddyTpsResult{Model: model}
	if cred == nil {
		out.Message = "凭据无法解析"
		return out
	}
	base := WorkBuddyChatBase(cred.Domain)
	body := workbuddyTpsBody(model)
	var speeds []float64
	outTokens := 0
	const runs = 3
	for i := 0; i < runs; i++ {
		res := a.probeHTTP(http.MethodPost, base+"/v2/chat/completions", a.WorkBuddyHeaders(cred, ""), body, 60*time.Second)
		if res.Err != nil || res.HTTP < 200 || res.HTTP >= 300 {
			continue
		}
		n, ok := workbuddyParseSseUsageTokens(res.Body)
		if !ok || n <= 0 || res.Duration <= 0 {
			continue
		}
		speeds = append(speeds, float64(n)/res.Duration.Seconds())
		outTokens = n
		out.Samples++
	}
	if out.Samples == 0 {
		out.Message = "上游没有返回可计时的输出"
		return out
	}
	out.OutputTokens = outTokens
	v := int(math.Round(workbuddyMedian(speeds)))
	out.TokensPerSec = &v
	out.OK = true
	return out
}

// workbuddyParseSseUsageTokens 从 SSE 流的 usage 帧取输出 token 数（插件 readTimedStream 同源字段）。
// 拿不到返回 false，不按字符数冒充 token. 
func workbuddyParseSseUsageTokens(body []byte) (int, bool) {
	for _, line := range strings.Split(string(body), "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		payload := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		if payload == "" || payload == "[DONE]" {
			continue
		}
		var j map[string]any
		if json.Unmarshal([]byte(payload), &j) != nil {
			continue
		}
		usage, _ := j["usage"].(map[string]any)
		if usage == nil {
			continue
		}
		if n, ok := usage["completion_tokens"].(float64); ok && n > 0 {
			return int(n), true
		}
	}
	return 0, false
}

// truncateWorkBuddyText 截断上游错误文本并去掉首尾空白（避免把整段响应写进界面）。
func truncateWorkBuddyText(s string, max int) string {
	s = strings.TrimSpace(s)
	if len(s) > max {
		s = s[:max] + "…"
	}
	return s
}

// workbuddyMedian 中位数（空数组返回 0）
func workbuddyMedian(v []float64) float64 {
	if len(v) == 0 {
		return 0
	}
	s := append([]float64(nil), v...)
	sort.Float64s(s)
	if len(s)%2 == 1 {
		return s[len(s)/2]
	}
	return (s[len(s)/2-1] + s[len(s)/2]) / 2
}
