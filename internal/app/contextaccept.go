// 上下文超限的默认处置：**默认拒绝并告知怎么设置**，仅管理员开启「接受降智」
// （settings.context_trim_accept=1）才允许网关裁剪历史后放行。
// 超限怎么处置只看 context_trim_accept，与 context_guard_mode 无关（后者只决定预算怎么算）。
// 窗口未知时仍放行：不知道上限就无从判断，拒绝会一刀切掉未配置窗口的渠道。
package app

import (
	"fmt"
)

// SettingCtxTrimAccept 「接受降智」开关（settings.context_trim_accept，默认 0）
//
//	0 → 超限直接拒绝（默认行为）
//	1 → 允许按完整轮次裁剪历史后放行（回答会变浅，故称「降智」）
const SettingCtxTrimAccept = "context_trim_accept"

// CtxTrimAccepted 管理员是否接受「降智」——超限时由网关自动裁剪历史
func (a *App) CtxTrimAccepted() bool {
	return a.SettingGet(SettingCtxTrimAccept, "0") == "1"
}

// CtxTrimAllowed 本次请求是否允许「裁剪后放行」，完全委托统一入口 CtxTrimAuthorized。
// 三态：密钥 trim_accept=1 允许、=0 拒绝、=-1/缺省跟随全局 settings.context_trim_accept。
// 本函数保留原名；与 context_guard_mode 无关（后者只决定预算怎么算）。
func (a *App) CtxTrimAllowed(key map[string]any) bool {
	return a.CtxTrimAuthorized(key)
}

// ctxOverflowReject 超限拒绝文案：给出估算值、上限与可操作建议。
// 不出现源名/密钥/上游真名。
func (a *App) ctxOverflowReject(est, budget int, b CtxBudget) string {
	winTxt := "未知"
	if b.Window != nil {
		winTxt = Itoa(*b.Window)
	}
	return fmt.Sprintf(
		"请求上下文约 %d token，超过该模型可用输入上限 %d token（窗口 %s，已为输出预留 %d token）。"+
			"网关默认不做静默裁剪，请缩短对话历史或减少粘贴内容后重试；"+
			"若确实需要这么长的输入，请改用上下文窗口更大的模型；"+
			"或请管理员在后台「系统设置 → 质量保障」开启「接受降智（超限自动裁剪）」，"+
			"由网关按完整轮次裁掉最早的历史后放行（回答质量会下降）。",
		est, budget, winTxt, b.Reserve)
}

// ctxOverflowRejectBudget 新预算口径下的超限拒绝文案（ContextBudget）。
// 含 context / limit / estimated 三个词供客户端与日志识别；不出现源名/密钥/上游真名。
func (a *App) ctxOverflowRejectBudget(est int64, b ContextBudget) string {
	winTxt := "未知"
	if b.Window > 0 {
		winTxt = Itoa(b.Window)
	}
	return fmt.Sprintf(
		"context_length_exceeded: estimated=%d limit=%d. "+
			"请求上下文约 %d token，超过该模型可用输入上限 %d token"+
			"（窗口 %s，输入限制 %d，已为输出预留 %d token，思考预算 %d token，安全余量 %d token）。"+
			"网关默认不做静默裁剪，请缩短对话历史或减少粘贴内容后重试；"+
			"若确实需要这么长的输入，请改用上下文窗口更大的模型；"+
			"或请管理员在后台「系统设置 → 质量保障」开启「接受降智（超限自动裁剪）」，"+
			"由网关按完整轮次裁掉最早的历史后放行（回答质量会下降）。",
		est, b.Available, est, b.Available, winTxt, b.InputLimit, b.OutputLimit, b.ThinkingBudget, b.SafetyMargin)
}
