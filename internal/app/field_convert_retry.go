// 上游 400 的「形态纠正」重试
//
// 与 field_reject.go 的分工：
//
//	field_reject.go   识别「上游不支持关闭思考」并记忆（能力事实）
//	本文件            上游**明确指出正确形态**时，把请求转换过去再试一次
//
// 为什么值得单独做（2026-11-23 实测，AMD 源 deepseek-flash）：
//
// 上游 400 原文已经把答案写在错误里了：
//
//	"thinking" is not supported on /v1/chat/completions and was not applied.
//	Use "reasoning_effort" (or "reasoning.effort") to control thinking.
//
// 早期实现只做「剥离」（删掉 thinking 再试），结果请求能跑通但**思考控制
// 彻底丢失**——客户端要的档位/开关全部作废，只是不再报错而已。
// 而错误信息本身说明了「换成 reasoning_effort 就能表达同一意图」，
// 转换比剥离明显更优：既保证请求可用，又保住用户的思考意图。
//
// 顺序：转换优先，转不了才剥离（见 failover.go 的三级降级）。
package app

import "strings"

// suggestFormFromError 从上游错误体里识别它推荐/要求的思考字段形态
//
// 只认「明确点名」的情形，不做任何猜测：猜错形态的代价是又一次 400，
// 那还不如老老实实剥离字段保证请求可用。
//
// 返回空串表示错误体没有给出形态线索。
func suggestFormFromError(body string) thinkFieldForm {
	if strings.TrimSpace(body) == "" {
		return ""
	}
	// 上游错误体是 JSON，里面的引号带反斜杠转义：
	//   ... Use \"reasoning_effort\" (or \"reasoning.effort\") to control ...
	// 直接按 `use "reasoning_effort"` 匹配会**永远不命中**（实测踩过）。
	// 统一先去掉反斜杠再匹配，两种写法都能覆盖。
	low := strings.ToLower(strings.ReplaceAll(body, `\"`, `"`))
	low = strings.ReplaceAll(low, `\`, "")

	// 上游点名 reasoning_effort / reasoning.effort 可用来控制思考
	for _, kw := range []string{
		`use "reasoning_effort"`,
		"use reasoning_effort",
		`use "reasoning.effort"`,
		"use reasoning.effort",
		"reasoning_effort instead",
		"try reasoning_effort",
		"reasoning_effort (or",
	} {
		if strings.Contains(low, kw) {
			return FormReasoningEffort
		}
	}

	// 上游点名 thinking 对象形态（少见于报错，但对称收录）
	for _, kw := range []string{
		`use "thinking"`,
		"use thinking object",
		"use thinking.type",
	} {
		if strings.Contains(low, kw) {
			return FormThinkingObject
		}
	}

	// 上游点名 enable_thinking
	for _, kw := range []string{
		`use "enable_thinking"`,
		"use enable_thinking",
	} {
		if strings.Contains(low, kw) {
			return FormEnableThinking
		}
	}
	return ""
}

// ConvertBodyToForm 把请求体的思考表达改写成指定形态
//
// 意图来自客户端原始表达（ParseClientIntent），形态来自上游错误里的建议。
// 返回 nil 表示无可转换内容（调用方据此跳过该级重试，直接走剥离）。
//
// 不修改入参：转换结果要用于重试，原 body 还要供后续换源使用。
func ConvertBodyToForm(body map[string]any, form thinkFieldForm) map[string]any {
	if body == nil || form == "" {
		return nil
	}
	intent := ParseClientIntent(body)
	if intent.IsZero() {
		return nil
	}

	// 客户端原本就用的这个形态：转换没有意义，交给剥离那级
	if DetectFormFromBody(body) == form {
		return nil
	}

	cp := copyMap(body)
	clearThinkFields(cp)

	if intent.Want == ThinkOff {
		if _, ok := renderOff(cp, form); !ok {
			return nil
		}
		return cp
	}
	effort := intent.Effort
	if effort == EffortEmpty {
		effort = EffortMedium
	}
	if _, ok := renderOn(cp, form, effort, thinkBudgetFor(effort, intent.Budget)); !ok {
		return nil
	}
	return cp
}

// recordSuggestedForm 记住「该源该模型实际认哪种形态」
//
// 这是 400 换来的第一手事实，比基线猜测可靠得多，所以直接写探测缓存，
// 后续同源请求在准备阶段就能按正确形态渲染，不必再撞一次 400。
func (a *App) recordSuggestedForm(sourceID int, model string, form thinkFieldForm) {
	if sourceID <= 0 || model == "" || form == "" {
		return
	}
	cap := a.CachedThinkCapability(sourceID, model)
	cap.Form = form
	// 只纠正形态，不擅自改 CanDisable：那需要真实探测「关闭是否被接受」，
	// 从一条参数报错里推不出这个结论。
	a.SaveThinkCapability(sourceID, model, cap)
}
