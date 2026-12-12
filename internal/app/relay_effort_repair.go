// 反代渠道 400 之后按上游回给的支持集合换算思考档位。
package app

import (
	"context"
	"strings"
)

// effortSetFromError 从上游错误体里抽出它声明支持的思考档位集合
//
// 返回空表示错误体没有给出可用的集合（调用方保持原样，交给下一级降级）。
func effortSetFromError(body string) []Effort {
	if strings.TrimSpace(body) == "" {
		return nil
	}
	// 错误体是 JSON，引号带反斜杠转义，先统一去掉再匹配
	low := strings.ToLower(body)
	low = strings.ReplaceAll(low, "\\\"", "\"")
	low = strings.ReplaceAll(low, "\\", "")

	var out []Effort
	seen := map[Effort]bool{}
	// 逐个扫描错误体里出现的档位词，按出现顺序去重。
	// 不做「先定位 one of 再切分」这类结构解析：各家写法差别太大，
	// 而档位词本身是封闭集合（none/low/medium/high/xhigh），
	// 直接在整段错误里扫反而更稳。
	for _, tok := range effortErrorTokens(low) {
		// "none" 单独认：probeRawCanonical 走的是上游原生档位表
		// （light/high/extra_high…），那里没有「不思考」这个概念，
		// 但上游拒绝关闭时恰恰会把 none 列进可选集合。
		if tok == string(EffortNone) {
			if !seen[EffortNone] {
				seen[EffortNone] = true
				out = append(out, EffortNone)
			}
			continue
		}
		if e, ok := probeRawCanonical(tok); ok && !seen[e] {
			seen[e] = true
			out = append(out, e)
		}
	}
	if len(out) < 2 {
		// 只认出一档时不可信：多半是错误文案里顺带提了一句
		// （如 "reasoning_effort must be a string"），不是支持集合。
		return nil
	}
	return out
}

// effortErrorTokens 把错误体切成候选词（按非字母字符分割）
func effortErrorTokens(low string) []string {
	isAlpha := func(b byte) bool { return b >= 'a' && b <= 'z' }
	out := make([]string, 0, 16)
	start := -1
	for i := 0; i < len(low); i++ {
		if isAlpha(low[i]) {
			if start < 0 {
				start = i
			}
			continue
		}
		if start >= 0 {
			out = append(out, low[start:i])
			start = -1
		}
	}
	if start >= 0 {
		out = append(out, low[start:])
	}
	return out
}

// retryWithConvertedEffort 上游拒绝档位/拒绝关闭时，按它回的支持集合换算后再试一次。
// 原样透传（passthrough）模式一律不动：那种模式要求上游报错原样回传。
func (a *App) retryWithConvertedEffort(ctx context.Context, src, sk map[string]any, keyPlain string,
	body map[string]any, at *AttemptResult, stream bool, policy CompatPolicy) *AttemptResult {

	if at == nil || at.OK || at.HTTP != 400 || body == nil {
		return at
	}
	if policy == CompatPassthrough {
		return at
	}
	if !relayProtoPassthrough(strOf(src, "protocol")) {
		return at
	}
	intent := ParseClientIntent(body)
	errBody := string(at.Body)
	want, ok := relayEffortFromRejection(body, errBody, intent)
	if !ok {
		return at
	}
	// 「关闭」在档位形态下没有直接对应值：落该源最低档，而最低档是哪一档
	// 由该源自己决定（优先上游刚回的支持集合，其次已探测到的能力）。
	if intent.Want == ThinkOff {
		if set := effortSetFromError(errBody); len(set) > 0 {
			want = lowestEffort(set)
		} else if cap := a.ResolveThinkCapability(src, strOf(body, "model")); len(cap.Efforts) > 0 {
			want = lowestEffort(cap.Efforts)
		}
	}
	converted := copyMap(body)
	converted["reasoning_effort"] = string(want)
	delete(converted, "thinking")
	if retry := a.attempt(ctx, src, sk, keyPlain, converted, stream); retry.OK || retry.HTTP != 400 {
		// 换算成功就把这次学到的结论记下来，下次直接按结论发，
		// 不必每个请求都先撞一次 400 再重试（那就是「每次请求都探一次」）。
		a.rememberEffortRejection(src, strOf(body, "model"), intent, want, errBody)
		return retry
	}
	return at
}

// rememberEffortRejection 把「上游拒了这个档位、改发那个值才通」写进能力记忆
//
// 两件事一起记：
//   - 关闭被拒 → CanDisable=false（下次要关闭时直接落最低档，不再撞 400）
//   - 错误体给了支持集合 → 用集合覆盖档位声明（下次就近归一就按它算）
//
// 只记实测事实：这个函数只在「换算后重试成功」时被调用。
func (a *App) rememberEffortRejection(src map[string]any, model string,
	intent ThinkingIntent, sent Effort, errBody string) {

	sid := intOf(src, "id")
	if sid <= 0 || model == "" {
		return
	}
	model = SourceRequestModelName(src, model)
	cap := a.CachedThinkCapability(sid, model)
	if set := effortSetFromError(errBody); len(set) > 0 {
		cap.Efforts = set
		// 集合里没有 none 就说明该源表达不了「不思考」
		cap.CanDisable = effortSupported(set, EffortNone)
		cap.CanDisableKnown = true
	} else if intent.Want == ThinkOff {
		cap.CanDisable = false
		cap.CanDisableKnown = true
		if len(cap.Efforts) == 0 && sent != EffortEmpty {
			// 连支持集合都没给：至少记住「最低能发这一档」
			cap.Efforts = []Effort{sent}
		}
	}
	if cap.Form == "" {
		cap.Form = FormReasoningEffort
	}
	if cap.Known() {
		a.SaveThinkCapability(sid, model, cap)
	}
}

// relayEffortFromRejection 上游拒绝档位时，算出该改发的值
//
// 返回 ok=false 表示错误体没给出可用集合，或换算结果与当前值相同
// （相同就没必要重试，重试只会再撞一次 400）。
func relayEffortFromRejection(body map[string]any, errBody string, intent ThinkingIntent) (Effort, bool) {
	if body == nil {
		return EffortEmpty, false
	}
	set := effortSetFromError(errBody)
	if len(set) == 0 {
		return EffortEmpty, false
	}
	cur, has := body["reasoning_effort"].(string)
	want := EffortEmpty
	if has {
		// 客户端口径优先（none/off/disabled 都算关闭），再退回原生口径
		if e, ok := effortFromString(cur); ok {
			want = e
		} else if e, ok := probeRawCanonical(cur); ok {
			want = e
		}
	}
	// 客户端要关闭：该源没有「不思考」这一档，落集合里最低的一档。
	// 这就是「转换」语义——把一个它表达不了的意图换成最接近的。
	if intent.Want == ThinkOff || want == EffortNone {
		got := lowestEffort(set)
		if has && got == want {
			return EffortEmpty, false
		}
		return got, true
	}
	if want == EffortEmpty {
		return EffortEmpty, false
	}
	if effortSupported(set, want) {
		return EffortEmpty, false // 集合里有这一档，说明拒绝不是取值引起的
	}
	got := nearestEffort(set, want)
	if has && got == want {
		return EffortEmpty, false
	}
	return got, true
}
