// 思考档位逐档实测：哨兵拒绝法 + 枚举扫描（原因见提交说明与知识库）。
package app

import "strings"

// effortProbeCandidates 各家上游可能出现的档位原始名，覆盖已知全部命名体系。
//
// 顺序不影响结论（全量扫描）：无法从名字预判哪家接受哪个，
// 只能逐个真发。归一后只保留 minimal/low/medium/high/xhigh/max 六种语义强度。
var effortProbeCandidates = []string{
	"minimal", "light", "low", "medium", "normal", "standard",
	"high", "extra_high", "xhigh", "max", "maximum",
}

// probeEffortSet 逐档实测某形态支持的强度档位；空 = 无法确定。
func (a *App) probeEffortSet(upURL string, headers []HeaderKV, base map[string]any,
	form thinkFieldForm) ([]Effort, string) {

	if !effortProbeFormHasLevel(form) {
		return nil, "" // 布尔形态（enable_thinking）没有档位概念，不算异常
	}
	if !a.probeEffortValidating(upURL, headers, base, form) {
		return nil, "上游不校验档位（传任意值都接受），档位语义无法确定"
	}
	var out []Effort
	seen := map[Effort]bool{}
	for _, raw := range effortProbeCandidates {
		e, ok := probeRawCanonical(raw)
		if !ok || seen[e] {
			continue
		}
		body := copyMap(base)
		if !effortProbeSetRaw(body, form, raw) {
			continue
		}
		if effortProbeAccepted(a.thinkProbeOnce(upURL, headers, body)) {
			seen[e] = true
			out = append(out, e)
		}
	}
	return out, ""
}

// probeEffortValidating 哨兵法：发非法档位串，4xx 才算上游真的校验。
func (a *App) probeEffortValidating(upURL string, headers []HeaderKV,
	base map[string]any, form thinkFieldForm) bool {

	body := copyMap(base)
	if !effortProbeSetRaw(body, form, "probe_sentinel_"+randomHex(8)) {
		return false
	}
	res := a.thinkProbeOnce(upURL, headers, body)
	if res == nil {
		return false
	}
	// 429/5xx 是限流或上游故障，不能据此判定「校验」——否则会把
	// 「被限流」误记成「这个档位不支持」，结论全错。
	if res.HTTP == 429 || res.HTTP >= 500 {
		return false
	}
	return res.HTTP >= 400
}

// effortProbeAccepted 一次探测响应是否算成功接受。
func effortProbeAccepted(res *UpstreamResponse) bool {
	return res != nil && res.HTTP >= 200 && res.HTTP < 300
}

// effortProbeFormHasLevel 该字段形态是否带「档位」概念。
//
// enable_thinking 只有布尔开关；thinking_object / reasoning_effort 才可调档。
func effortProbeFormHasLevel(form thinkFieldForm) bool {
	return form == FormReasoningEffort || form == FormThinkingObject
}

// effortProbeSetRaw 按形态写入**原始**档位值（不做归一）。
//
// 与 renderOn 的区别：renderOn 写的是网关内部 Effort 常量，
// 探测必须能写入上游原生的任意字符串（如 extra_high），否则测不出真实集合。
func effortProbeSetRaw(body map[string]any, form thinkFieldForm, raw string) bool {
	switch form {
	case FormReasoningEffort:
		body["reasoning_effort"] = raw
		return true
	case FormThinkingObject:
		body["thinking"] = map[string]any{"type": "enabled", "level": raw}
		return true
	}
	return false
}

// probeRawCanonical 上游原生档位名 → 网关内部档位。
//
// 比 effort.go 的 effortCanonical 更宽：探测要如实记录「上游确实接受了这个值」，
// 不能因为网关不认识它的别名就丢弃。effortCanonical 覆盖主流写法，这里补等价别名。
func probeRawCanonical(raw string) (Effort, bool) {
	if c, ok := effortCanonical(raw); ok {
		return Effort(c), true
	}
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "normal", "standard":
		return EffortMedium, true
	case "maximal", "ultra":
		return EffortMax, true
	}
	return "", false
}

// probeEffortsForForm 先确认能开思考，再逐档实测支持集合；测不出时退回保守档位。
func (a *App) probeEffortsForForm(upURL string, headers []HeaderKV, base map[string]any,
	form thinkFieldForm) []Effort {

	onBody, okOn := renderOn(copyMap(base), form, EffortHigh, 0)
	if !okOn || !effortProbeAccepted(a.thinkProbeOnce(upURL, headers, onBody)) {
		return nil
	}
	if set, _ := a.probeEffortSet(upURL, headers, base, form); len(set) > 0 {
		return set
	}
	return []Effort{EffortMinimal, EffortLow, EffortMedium, EffortHigh, EffortXHigh, EffortMax}
}
