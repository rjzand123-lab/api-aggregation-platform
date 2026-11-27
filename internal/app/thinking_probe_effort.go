// 思考档位逐档实测：用哨兵拒绝法 + 枚举扫描，替换「只试 high 就断言三档」。
//
// 背景（2026-11-27 线上排查）：通用探测原先只发一次 reasoning_effort=high，
// 只要这次成功就断定该源支持 [low,medium,high]。但实测各家差异极大——
// Trae 只接受 high/extra_high（最低就是高级档），WorkBuddy 干脆不校验。
// 旧逻辑把「最低 high」的源误判成「支持 low」，于是客户端要 low 就永远发 low，
// 表现为「明明开了思考却明显变傻」，而日志里一切正常。
//
// 关联：thinking_probe.go（探测主流程）、workbuddy_probe_effort.go（同类思路，
// 反代专用版本）、effort.go（effortCanonical 归一）、effort_order.go（nearestEffort）。
package app

import "strings"

// effortProbeCandidates 各家上游可能出现的档位原始名，覆盖已知全部命名体系。
//
// 顺序不影响结论（全量扫描）：无法从名字预判哪家接受哪个，
// 只能逐个真发。归一后只保留 low/medium/high/xhigh 四种语义强度。
var effortProbeCandidates = []string{
	"minimal", "light", "low", "medium", "normal", "standard",
	"high", "extra_high", "xhigh", "max", "maximum",
}

// probeEffortSet 逐档实测某形态到底支持哪些强度档位。
//
// 返回归一后的档位列表（空 = 无法确定）；note 非空时说明为何无法确定，
// 供管理员在后台看到「为什么这个模型没有档位数据」。
//
// 成本：哨兵 1 次 + 每个候选值 1 次（最多 len(effortProbeCandidates) 次）。
// 哨兵被接受时立即返回，说明上游不校验，后续逐个试没有意义。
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

// probeEffortValidating 哨兵法：判断上游是否真的校验档位取值。
//
// 发一个绝不可能是合法档位的随机串：
//   - 被拒（4xx）→ 上游确实校验 → 逐档扫描的结论可信
//   - 被接受     → 上游根本不看这个字段 → 任何「支持哪些档位」都是假的
//
// 与 workbuddy_probe_effort.go 同一思路，区别是不依赖反代协议的专用头部，
// 走通用 BaseURL + probeHeaders，因此可用于任意 openai 协议源。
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
		return EffortXHigh, true
	}
	return "", false
}

// probeEffortsForForm 先确认「能开高思考」，再逐档实测真实支持的强度集合。
//
// 分两步的理由：canOn 决定「这个形态能不能用来调档」，档位集合决定
// 「能调到哪几档」。前者失败就没必要花候选值那十来次请求。
//
// 实测不出集合时退回三档保守值：上游不校验档位意味着发什么都不报错，
// 此时按旧行为处理至少不会比原来更差；真正的语义差异交给 nearestEffort
// 在拿到别的源数据后自然收敛。
func (a *App) probeEffortsForForm(upURL string, headers []HeaderKV, base map[string]any,
	form thinkFieldForm) []Effort {

	onBody, okOn := renderOn(copyMap(base), form, EffortHigh, 0)
	if !okOn || !effortProbeAccepted(a.thinkProbeOnce(upURL, headers, onBody)) {
		return nil
	}
	if set, _ := a.probeEffortSet(upURL, headers, base, form); len(set) > 0 {
		return set
	}
	return []Effort{EffortLow, EffortMedium, EffortHigh}
}