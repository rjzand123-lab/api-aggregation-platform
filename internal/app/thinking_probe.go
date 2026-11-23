// 上游思考能力探测
//
// 背景：要做「客户端意图 → 上游字段」的语义翻译，必须知道每个上游
// 实际认哪种形态、能否关闭思考、支持哪些强度档。这些信息库里基本为空
// （实测 model_meta.supports_reasoning 全 NULL、effort_json 仅 1 条）。
//
// 探测策略（成本低、可重复）：
//
//	第 1 步：发一条**不带任何思考字段**的最小请求
//	         → 记下「默认是否思考」，同时确认该源可用
//	第 2 步：按形态候选逐个试「关闭思考」，看哪个被接受
//	         候选顺序按源协议从最可能到最不可能
//	第 3 步：对每种形态再试「开启高思考」，确认能否调档
//
// 成本控制：
//   - 请求体极小（messages 只有 "hi"、不带 tools、不带 max_tokens）
//   - 结果写 Redis 缓存（TTL 24h），不每次请求都探
//   - 探测失败不阻断主流程，回退到「能力未知」的保守策略
//
// 为什么不用一次请求搞定：不同形态对同一上游的接受度不同，
// 必须分别试才能知道「该源认哪一个」（moss 实测只认一部分，多字段并存直接 400）。
package app

import (
	"encoding/json"
	"net/http"
	"strings"
	"time"
)

// thinkProbeCacheKey 探测结果缓存键（按源+模型）
func thinkProbeCacheKey(sourceID int, model string) string {
	return "thinkcap:" + itoa(sourceID) + ":" + model
}

// thinkCapCache 序列化形态（ThinkCapability 含 slice，转成可存字符串）
type thinkCapCache struct {
	Form       string   `json:"form"`
	CanDisable bool     `json:"can_disable"`
	Efforts    []string `json:"efforts"`
	DefaultOn  bool     `json:"default_on"`
	ProbedAt   int64    `json:"probed_at"`
}

// CachedThinkCapability 读缓存的探测结果；无缓存返回零值
func (a *App) CachedThinkCapability(sourceID int, model string) ThinkCapability {
	if sourceID <= 0 || model == "" {
		return ThinkCapability{}
	}
	raw, err := a.Redis.Get(thinkProbeCacheKey(sourceID, model))
	if err != nil || strings.TrimSpace(raw) == "" {
		return ThinkCapability{}
	}
	var c thinkCapCache
	if json.Unmarshal([]byte(raw), &c) != nil {
		return ThinkCapability{}
	}
	cap := ThinkCapability{
		Form:       thinkFieldForm(c.Form),
		CanDisable: c.CanDisable,
		DefaultOn:  c.DefaultOn,
	}
	for _, e := range c.Efforts {
		cap.Efforts = append(cap.Efforts, Effort(e))
	}
	return cap
}

// SaveThinkCapability 存探测结果（TTL 24h：上游可能升级，不宜永久固化）
func (a *App) SaveThinkCapability(sourceID int, model string, cap ThinkCapability) {
	if sourceID <= 0 || model == "" || !cap.Known() {
		return
	}
	c := thinkCapCache{
		Form:       string(cap.Form),
		CanDisable: cap.CanDisable,
		DefaultOn:  cap.DefaultOn,
		ProbedAt:   time.Now().Unix(),
	}
	for _, e := range cap.Efforts {
		c.Efforts = append(c.Efforts, string(e))
	}
	if b, err := json.Marshal(c); err == nil {
		a.Redis.SetEX(thinkProbeCacheKey(sourceID, model), 86400, string(b))
	}
}

// ResolveThinkCapability 取该源/模型的思考能力
//
// 优先级：Redis 探测缓存 → 源手动配置 → 未知
//
// 不在这里做在线探测：那是耗时操作，不能挂在请求路径上。
// 在线探测由后台「测试连接 / 探测能力」显式触发，或由
// ProbeThinkCapability 在管理员点击时调用。
func (a *App) ResolveThinkCapability(src map[string]any, model string) ThinkCapability {
	if cap := a.CachedThinkCapability(intOf(src, "id"), model); cap.Known() {
		return cap
	}
	return CapabilityFromConfig(src)
}

// thinkProbeForms 探测顺序：按「最常见 → 最少见」
//
// 顺序影响探测请求数：命中早的源试得少。理由：
//   - thinking_object 在 DeepSeek/Anthropic 系最常见
//   - reasoning_effort 在 OpenAI 系与多数中转常见
//   - enable_thinking 主要通义系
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
		"model":    SourceMapModel(src, model),
		"messages": []any{map[string]any{"role": "user", "content": "hi"}},
		"stream":   false,
	}
	headers := a.probeHeaders(src, key)

	// 第 1 步：不带思考字段，看默认是否思考
	defRes := a.thinkProbeOnce(upURL, headers, base)
	if defRes == nil || defRes.HTTP < 200 || defRes.HTTP >= 300 {
		if defRes != nil {
			return ThinkCapability{}, "基础探测失败 HTTP " + itoa(defRes.HTTP)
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

		// 试开高思考，确认能否调档
		efforts := []Effort{}
		onBody := copyMap(base)
		onBody, okOn := renderOn(onBody, form, EffortHigh, 0)
		canOn := false
		if okOn {
			onRes := a.thinkProbeOnce(upURL, headers, onBody)
			canOn = onRes != nil && onRes.HTTP >= 200 && onRes.HTTP < 300
		}
		if canOn {
			efforts = []Effort{EffortLow, EffortMedium, EffortHigh}
		}

		if canDisable || canOn {
			best = ThinkCapability{
				Form:       form,
				CanDisable: canDisable,
				Efforts:    efforts,
				DefaultOn:  defaultOn,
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

// ProbeSourceKey 取该源第一个可用密钥的明文（供外部诊断工具调用）
func (a *App) ProbeSourceKey(sourceID int) string {
	var src map[string]any
	row, err := a.DB.QueryRow("SELECT * FROM api_sources WHERE id=?", sourceID)
	if err != nil || row == nil {
		return ""
	}
	src = row
	return a.probeKey(src)
}

// LoadSource 按 id 读源（供外部诊断工具调用）
func (a *App) LoadSource(sourceID int) map[string]any {
	row, err := a.DB.QueryRow("SELECT * FROM api_sources WHERE id=?", sourceID)
	if err != nil {
		return nil
	}
	return row
}

// StringOfPublic 取 map 里的字符串（供外部诊断工具调用）
func StringOfPublic(v any) string {
	s, _ := v.(string)
	return s
}
