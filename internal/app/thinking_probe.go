// 上游思考能力探测：三步探测（不带思考字段确认可用→试关闭形态→试开启高思考），
// 请求极小、结果写 Redis 24h、失败不阻断主流程回退「能力未知」。
// 详细决策记录已移入知识库与提交说明。
package app

import (
	"encoding/json"
	"net/http"
	"strings"
	"time"
)

// thinkProbeForms 探测顺序按「最常见→最少见」，命中越早探测请求越少。
var thinkProbeForms = []thinkFieldForm{
	FormThinkingObject,
	FormReasoningEffort,
	FormEnableThinking,
}

// ProbeThinkCapability 在线探测某源/模型的思考能力
//
// 会真实发若干条最小请求到上游（有成本，但极小）。返回探测结果与说明。
// 任何一步失败都不 panic，最差返回「未知」。
func (a *App) ProbeThinkCapability(src map[string]any, model string) (ThinkCapability, string) {
	key := a.probeKey(src)
	if key == "" {
		return ThinkCapability{}, "该源没有可用的上游密钥"
	}
	upURL := strings.TrimSpace(strOf(src, "base_url"))
	if upURL == "" {
		return ThinkCapability{}, "该源未配置请求地址"
	}

	// 基础请求体：极小、不带 tools、不带 max_tokens（推理类模型会拒绝）
	base := map[string]any{
		"model":    a.UpstreamModelFor(src, model),
		"messages": []any{map[string]any{"role": "user", "content": "hi"}},
		"stream":   false,
	}
	headers := a.probeHeaders(src, key)

	// 第 1 步：不带思考字段，看默认是否思考
	defRes := a.thinkProbeOnce(upURL, headers, base)
	if defRes == nil || defRes.HTTP < 200 || defRes.HTTP >= 300 {
		if defRes != nil {
			return ThinkCapability{}, "基础探测失败 HTTP " + Itoa(defRes.HTTP)
		}
		return ThinkCapability{}, "基础探测失败（无响应）"
	}
	defaultOn := thinkProbeSawReasoning(defRes.Body)

	// 第 2 步 + 第 3 步：逐个形态试「关」与「开」
	best := ThinkCapability{}
	var notes []string
	for _, form := range thinkProbeForms {
		offBody := copyMap(base)
		offBody, okOff := renderOff(offBody, form)
		if !okOff {
			continue
		}
		offRes := a.thinkProbeOnce(upURL, headers, offBody)
		canDisable := offRes != nil && offRes.HTTP >= 200 && offRes.HTTP < 300 &&
			!thinkProbeSawReasoning(offRes.Body)

		// 试开高思考，并逐档实测该形态真实支持的强度集合。
		//
		// 旧实现只试 EffortHigh 一次，成功就断言 [low,medium,high]，
		// 会把「最低就是 high」的源误判成支持 low（详见 thinking_probe_effort.go）。
		efforts := a.probeEffortsForForm(upURL, headers, base, form)
		canOn := len(efforts) > 0

		if canDisable || canOn {
			best = ThinkCapability{
				Form:            form,
				CanDisable:      canDisable,
				CanDisableKnown: true,
				Efforts:         efforts,
				DefaultOn:       defaultOn,
			}
			notes = append(notes, string(form)+"=可用")
			break // 找到第一个可用形态即可，避免多形态并存触发严格源 400
		}
		notes = append(notes, string(form)+"=不可用")
	}

	if !best.Known() {
		return ThinkCapability{DefaultOn: defaultOn},
			"所有形态均不可用（" + strings.Join(notes, "，") + "）"
	}
	best.DefaultOn = defaultOn
	a.SaveThinkCapability(intOf(src, "id"), model, best)
	return best, "探测成功：" + strings.Join(notes, "，") +
		"，默认" + map[bool]string{true: "思考", false: "不思考"}[defaultOn]
}

// thinkProbeHeaders 构造探测请求头（与转发路径同源，避免 UA 差异导致结论不准）
func (a *App) probeHeaders(src map[string]any, key string) []HeaderKV {
	up, err := a.BuildRequest(src, key, map[string]any{
		"model":    "probe",
		"messages": []any{},
	}, false)
	if err != nil {
		return []HeaderKV{{Name: "Authorization", Value: "Bearer " + key}}
	}
	return up.Headers
}

// thinkProbeOnce 发一次探测请求（不流式、超大响应截断）
func (a *App) thinkProbeOnce(url string, headers []HeaderKV, body map[string]any) *UpstreamResponse {
	raw, err := json.Marshal(body)
	if err != nil {
		return nil
	}
	res := a.probeHTTP(http.MethodPost, url, headers, raw, 30*time.Second)
	if res == nil {
		return nil
	}
	return res
}

// thinkProbeSawReasoning 响应里是否含思考内容
//
// 各家字段名不同，全部覆盖；任一命中即视为「产生了思考」。
func thinkProbeSawReasoning(body []byte) bool {
	if len(body) == 0 {
		return false
	}
	var doc map[string]any
	if json.Unmarshal(body, &doc) != nil {
		return false
	}
	ch, ok := doc["choices"].([]any)
	if !ok || len(ch) == 0 {
		return false
	}
	c0, ok := ch[0].(map[string]any)
	if !ok {
		return false
	}
	msg, ok := c0["message"].(map[string]any)
	if !ok {
		return false
	}
	for _, f := range []string{"reasoning_content", "reasoning", "thinking", "reasoning_details"} {
		if v, ok := msg[f]; ok && v != nil {
			switch t := v.(type) {
			case string:
				if strings.TrimSpace(t) != "" {
					return true
				}
			case []any:
				if len(t) > 0 {
					return true
				}
			case map[string]any:
				if len(t) > 0 {
					return true
				}
			}
		}
	}
	return false
}

// LoadSource 按 id 读源（探测与诊断共用）
func (a *App) LoadSource(sourceID int) map[string]any {
	row, err := a.DB.QueryRow("SELECT * FROM api_sources WHERE id=?", sourceID)
	if err != nil {
		return nil
	}
	return row
}
