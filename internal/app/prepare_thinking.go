// 思考开关（thinking）的档位判定与注入：模型级 → 源级 → 自动。
//
// 从 prepare_part3.go 拆出（该文件当时 212 行，而豁免声明写的是 209 行）。
// 与整形流水线的区别：这里读的是**配置**（model_meta.thinking_mode、
// api_sources.thinking_mode），产出「该不该往 body 里写 thinking」；
// 而流水线关心的是字段之间的顺序与形态。备源路径（attempt_build.go）
// 只用到这里的判定与注入，不需要整条流水线。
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
	// 不再注入 temperature=0.1：无需求依据，且是静默改写。0.1 显著抑制多样性，
	// 对需要发散/多方案的场景直接变呆。客户端不传就交给上游默认，符合未指定不干预铁律。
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

// effectiveThinkingMode 模型级优先，其次源级，都未设置则自动
//
// 2026-11-30 修（P1-1）：模型级读取必须用**归一后的源内模型身份**。
// 原实现直接拿请求链路上的 model 查 ModelMetaAll，而该值可能是对外别名
// （family 模式下 SelectFamilyModel 返回的就是别名），于是
// model_meta.thinking_mode 永远读不到，配置形同虚设。
// 与 ModelCapIntFor 的修复是同一类错位，这里补上。
func (a *App) effectiveThinkingMode(src map[string]any, model string) int {
	// 模型级：model_meta.thinking_mode（别名归一后再查）
	if mm := a.ModelMetaAll()[intOf(src, "id")][SourceRequestModelName(src, model)]; mm != nil {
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
