// WorkBuddy 思考档位实测（哨兵拒绝法）。
//
// 对齐 PHP common/workbuddy-probe-effort.php + common/workbuddy-probe-core.php：
//
// 上游模型目录不声明每个模型支持哪些 reasoning_effort（思考档位）。猜不得——
// 有的模型只收 low/medium/high，有的额外收 xhigh/max，还有的传什么都收。所以只能实测。
//
// 哨兵拒绝法（判定顺序）：
//  1. baseline（不带 effort）必须成功 —— 证明模型、凭据、链路本身是通的，
//     否则本次结论一律 unknown（不能把「链路坏了」误判成「没有档位」）。
//  2. 发一个随机哨兵值（probe_sentinel_xxxx）：
//     · 被接受 → 上游根本不校验该字段 → non-validating，不提供任何档位
//     · 被拒绝 → 证明上游确实校验 → 才逐档扫描
//  3. 逐档扫描候选值，只保留被接受的。
//
// 结论只有三种，都不会撒谎：
//
//	validating     = 确实校验，附上被接受的档位列表
//	non-validating = 不校验，档位无意义
//	unknown        = 无法判断（附原因）
//
// 成本：每次实测最少 2 次、最多 2+N 次极小请求（max_tokens 16 或 1，prompt 固定 ping）。
//
// 关联：internal/app/workbuddy.go（凭据/头部/基址）、internal/httpsrv/adminrelayproviders.go（路由）
package app

import (
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// 档位候选（与 PHP WORKBUDDY_PROBE_EFFORTS 一致）
var workbuddyProbeEfforts = []string{"low", "medium", "high", "xhigh", "max"}

// 探测用固定 prompt（不含任何用户内容）
const workbuddyProbePrompt = "ping"

// 单次探测输出上限：越小越省钱，但国际版部分模型拒绝 1（最低 16）
const (
	workbuddyProbeMaxTokensIntl = 16
	workbuddyProbeMaxTokensCN   = 1
)

// 单个档位请求超时（秒）
const workbuddyProbeTimeout = 30

// 上游错误体截断长度
const workbuddyProbeErrLimit = 300

// workbuddyProbeSend 发一次探测请求
func (a *App) workbuddyProbeSend(cred *WorkBuddyCred, model string, effort *string) (int, string, string) {
	domain := cred.Domain
	region := WorkBuddyRegion(domain)
	base := WorkBuddyChatBase(domain)

	messages := []map[string]any{}
	if region == "global" {
		// 国际版网关要求首条为 system，否则 400/11128
		messages = append(messages, map[string]any{"role": "system", "content": "You are a helpful assistant."})
	}
	messages = append(messages, map[string]any{"role": "user", "content": workbuddyProbePrompt})

	body := map[string]any{
		"model":      model,
		"stream":     true,
		"messages":   messages,
		"max_tokens": map[bool]any{true: workbuddyProbeMaxTokensIntl, false: workbuddyProbeMaxTokensCN}[region == "global"],
	}
	if effort != nil {
		body["reasoning_effort"] = *effort
	}

	raw, _ := json.Marshal(body)
	headers := a.WorkBuddyHeaders(cred, "")

	res := a.probeHTTP(http.MethodPost, base+"/v2/chat/completions", headers, raw, workbuddyProbeTimeout*time.Second)
	if res.Err != nil {
		return 0, "", res.Err.Error()
	}
	return res.HTTP, string(res.Body), ""
}

// workbuddyProbeAccepted 判定一次探测响应是否算「被接受」
//
// Trae/WorkBuddy 这类私有网关常以 HTTP 200 + 错误体回失败，
// 所以不能只看 http 码：2xx 且响应体不像错误信封才算接受。
func workbuddyProbeAccepted(httpCode int, body string) bool {
	if httpCode < 200 || httpCode >= 300 {
		return false
	}
	head := strings.TrimSpace(body[:min(200, len(body))])
	// 空 body（流式被中断等）不算明确接受
	if head == "" {
		return false
	}
	// 明显的错误信封（HTTP 200 但 code != 0）
	if strings.HasPrefix(head, "{") {
		var j map[string]any
		if json.Unmarshal([]byte(body[:min(4000, len(body))]), &j) == nil {
			if code, ok := j["code"]; ok {
				if f, ok := code.(float64); ok && int(f) != 0 {
					return false
				}
			}
		}
	}
	// SSE 正常会有 data: 行
	return strings.Contains(body, "data:") || strings.Contains(body, `"choices"`) || strings.Contains(body, `"delta"`)
}

// workbuddyProbeIsEffortRejection 判定一次拒绝是否「因为 effort 字段非法」
//
// 只有确证是「字段/取值不被接受」才继续扫描；因限流、余额、鉴权失败而拒绝的，
// 一律 unknown —— 否则会把 429 当成「这个档位不支持」，结论全错。
func workbuddyProbeIsEffortRejection(httpCode int, body string) bool {
	if httpCode == 429 || httpCode == 401 || httpCode == 403 {
		return false
	}
	lower := strings.ToLower(body)
	for _, needle := range []string{
		"reasoning_effort", "reasoning effort", "invalid effort", "unsupported effort",
		"invalid parameter", "unrecognized", "unknown field", "invalid_argument",
		"invalid value", "not supported",
	} {
		if strings.Contains(lower, needle) {
			return true
		}
	}
	// 上游对非法字段常用 400
	return httpCode == 400
}

// workbuddyProbeSentinel 随机哨兵值（与 PHP workbuddy_probe_sentinel 一致）
func workbuddyProbeSentinel() string {
	return "probe_sentinel_" + randomHex(12)
}

// workbuddyProbeReason 把一次失败转成可读原因
func workbuddyProbeReason(stage string, httpCode int, body, err string) string {
	detail := ""
	if err != "" {
		detail = " (" + err + ")"
	} else if body != "" {
		detail = " " + truncateString(strings.TrimSpace(body), workbuddyProbeErrLimit)
	}
	return stage + " HTTP " + strconv.Itoa(httpCode) + detail
}

// WorkBuddyProbeEffort 实测一个模型支持哪些思考档位
//
// 返回 map：validation / efforts / requests / reason（对齐 PHP 返回结构）。
func (a *App) WorkBuddyProbeEffort(cred *WorkBuddyCred, model string) map[string]any {
	requests := 0

	// 1) baseline：必须成功，否则无从判断
	requests++
	httpCode, body, err := a.workbuddyProbeSend(cred, model, nil)
	if !workbuddyProbeAccepted(httpCode, body) {
		return map[string]any{
			"validation": "unknown", "efforts": []string{}, "requests": requests,
			"reason": workbuddyProbeReason("baseline", httpCode, body, err),
		}
	}

	// 2) 哨兵：若被接受 → 上游不校验该字段 → 档位无意义
	requests++
	sentinel := workbuddyProbeSentinel()
	httpCode, body, err = a.workbuddyProbeSend(cred, model, &sentinel)
	if workbuddyProbeAccepted(httpCode, body) {
		return map[string]any{
			"validation": "non-validating", "efforts": []string{}, "requests": requests,
			"reason": "上游不校验 reasoning_effort，任何档位都会被接受，因此不提供档位选项",
		}
	}
	if !workbuddyProbeIsEffortRejection(httpCode, body) {
		return map[string]any{
			"validation": "unknown", "efforts": []string{}, "requests": requests,
			"reason": workbuddyProbeReason("sentinel", httpCode, body, err),
		}
	}

	// 3) 逐档扫描
	accepted := []string{}
	for _, effort := range workbuddyProbeEfforts {
		requests++
		httpCode, body, err = a.workbuddyProbeSend(cred, model, &effort)
		if workbuddyProbeAccepted(httpCode, body) {
			accepted = append(accepted, effort)
			continue
		}
		if workbuddyProbeIsEffortRejection(httpCode, body) {
			continue
		}
		// 出现无法归因的失败：整轮作废，不返回半份结论
		return map[string]any{
			"validation": "unknown", "efforts": []string{}, "requests": requests,
			"reason": workbuddyProbeReason("level "+effort, httpCode, body, err),
		}
	}
	return map[string]any{
		"validation": "validating", "efforts": accepted, "requests": requests, "reason": "",
	}
}

// min 辅助（Go 1.21+ 内置 min，这里显式定义避免依赖版本）
func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}
