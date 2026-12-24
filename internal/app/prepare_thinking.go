// 思考开关（thinking）的档位判定与注入：模型级 → 源级 → 自动。
// 这里读的是配置（model_meta.thinking_mode、api_sources.thinking_mode），
// 产出「该不该往 body 里写 thinking」；整形流水线只关心字段顺序与形态。
package app

import (
	"strings"
)

// ThinkingMode 取值
const (
	ThinkingModeAuto = 0
	ThinkingModeOn   = 1
	ThinkingModeOff  = 2
)

// applyThinkingMode 按「模型级 → 源级 → 自动」的优先级决定是否注入 thinking
//
// 注意：ThinkingModeOff 不在这里处理。它是源级能力声明，必须无条件生效，
// 由调用方在进入本函数前先判定并清理（见 PrepareUpstreamRequestEx 第 6 步），
// 否则客户端一旦自带 thinking 就会把这个声明压掉。
func (a *App) applyThinkingMode(body map[string]any, model string, src map[string]any, key map[string]any) {
	mode := a.effectiveThinkingMode(src, model)

	if mode == ThinkingModeOn {
		if _, ok := body["thinking"]; !ok {
			body["thinking"] = map[string]any{"type": "enabled"}
		}
		return
	}

	// 自动（旧规则）：密钥开启 ds_opt 且模型名 deepseek 开头才注入。
	// 2026-12-02 修：参数从 client *Client 改为 key map[string]any，让备源路径
	// （prepareForAttempt 之前传 nil）也能读到密钥的 ds_opt——否则切到备源后
	// ds_opt=1 的用户不再注入 thinking，同一对话主源思考、备源不思考，表现变呆。
	dsOpt := intOf(key, "ds_opt")
	if dsOpt != 1 || !strings.HasPrefix(strings.ToLower(model), "deepseek") {
		return
	}
	if _, ok := body["thinking"]; !ok {
		body["thinking"] = map[string]any{"type": "enabled"}
	}
	// 只补开关不补档位，上游会按默认档（通常偏高）思考。客户端没表达
	// 思考意图时才走到这里，此时补该源支持的最低档；客户端显式给了
	// 档位（body 已有 reasoning_effort）则不动。
	if _, has := body["reasoning_effort"]; !has {
		if e := a.lowestThinkingEffort(src, model); e != "" {
			body["reasoning_effort"] = e
			applyThinkBudget(body, Effort(e), 0)
		}
	}
	// workBuddy 上游只认开关不认档位（2026-12-24 实测：预算/档位都不改变思考量）。
	// 本函数注入的最低档也会被上游当成「思考」，这里收尾成开关，否则客户端没提
	// 思考时自动注入的那条路仍会疯狂思考。
	if lowerTrim(strOf(src, "protocol")) == "workbuddy" {
		if e, ok := body["reasoning_effort"].(string); ok && (Effort(e) == EffortLow || Effort(e) == EffortMinimal) {
			delete(body, "reasoning_effort")
			body["thinking"] = map[string]any{"type": "disabled"}
		}
	}
	// 不再注入 temperature=0.1：无需求依据，且是静默改写。0.1 显著抑制多样性，
	// 对需要发散/多方案的场景直接变呆。客户端不传就交给上游默认，符合未指定不干预铁律。
}

// lowestThinkingEffort 取该源该模型可用的最低「思考」档位（排除 none）。
// 只在能力形态明确是 reasoning_effort 时返回，其他形态不猜字段名。
func (a *App) lowestThinkingEffort(src map[string]any, model string) string {
	cap := a.ResolveThinkCapability(src, model)
	if cap.Form != FormReasoningEffort {
		return ""
	}
	best, found := EffortEmpty, false
	for _, e := range cap.Efforts {
		if e == EffortNone {
			continue
		}
		if !found || effortOrder(e) < effortOrder(best) {
			best, found = e, true
		}
	}
	if !found {
		return string(EffortLow)
	}
	return string(best)
}

// applyThinkingGate 第 6 步：源级「从不发送」优先，其次才按配置注入
//
// 主源（prepare_part3.go）与备源（attempt_build.go）共用，避免两处各写
// 一遍后悄悄分叉——之前反代分支就是这么长出两份的。
func (a *App) applyThinkingGate(body map[string]any, src map[string]any, model string,
	intent ThinkingIntent, key map[string]any) {

	// 「从不发送」是源级能力声明，必须无条件生效（曾套在 intent.IsZero() 里，
	// 客户端一带 thinking 就被压掉 → 上游 400）。它清的是**全部**思考类字段，
	// 不只 thinking：客户端会换 enable_thinking / preserve_thinking 等方言。
	if a.effectiveThinkingMode(src, model) == ThinkingModeOff {
		clearThinkFields(body)
		return
	}
	if intent.IsZero() {
		a.applyThinkingMode(body, model, src, key)
	}
}

// effectiveThinkingMode 模型级优先，其次源级，都未设置则自动。
// 模型级必须用归一后的源内模型身份查，否则别名永远读不到配置。
func (a *App) effectiveThinkingMode(src map[string]any, model string) int {
	// 模型级：model_meta.thinking_mode（别名归一后再查）
	if mm := a.ModelMetaAll()[intOf(src, "id")][a.CapabilityModelNameFor(src, model)]; mm != nil {
		if mm.ThinkingMode == ThinkingModeOn || mm.ThinkingMode == ThinkingModeOff {
			return mm.ThinkingMode
		}
	}
	// 源级：api_sources.thinking_mode
	switch intOf(src, "thinking_mode") {
	case ThinkingModeOn:
		return ThinkingModeOn
	case ThinkingModeOff:
		return ThinkingModeOff
	}
	return ThinkingModeAuto
}
