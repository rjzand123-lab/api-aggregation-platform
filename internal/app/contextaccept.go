// 上下文超限的默认处置（2026-11-28 需求）：**默认拒绝并告知怎么设置**，
// 只有管理员显式开启「接受降智」才允许网关自动裁剪历史后放行。
//
// 背景（线上实测 2026-11-28 14:07，源 75 密钥 780）：
//
//	{"error":{"message":"This model's maximum context length is 256000 tokens.
//	 However, your messages resulted in 260814 tokens.","code":"context_length_exceeded"}}
//
// 此前透明模式（默认）对超限只记一条告警、请求原样发出，于是上游回 400，
// 客户端拿到的是一句上游原文——既不知道超了多少、也不知道该怎么改，
// 而且每超一次就白打一次上游（源 75 的 302946 预算配置高于真实 256000 窗口时尤其明显）。
//
// 现在的口径：
//   - 预算可算（窗口/显式预算已知）且估算超预算 → 默认 400 拒绝，
//     文案给出估算值、可用预算与两条可操作的出路；
//   - 开了「接受降智」（或模式本身已是平衡/保护）→ 按完整轮次裁剪后放行；
//   - 窗口未知 → 仍然放行：不知道上限就无从判断，拒绝等于把所有
//     未配置窗口的渠道一刀切掉。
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

// ctxTrimAllowed 本次请求是否允许「裁剪后放行」
//
// 平衡(1)/保护(2)两种模式本身就是「接受裁剪」的显式选择，等价于已开开关；
// 透明(0)模式必须显式开启 context_trim_accept，否则超限一律拒绝。
func (a *App) ctxTrimAllowed(mode int) bool {
	if mode == CtxBalanced || mode == CtxProtect {
		return true
	}
	return a.CtxTrimAccepted()
}

// ctxOverflowReject 超限拒绝文案
//
// 要求（2026-11-28）：「通过返回的内容去和他讲，告诉他怎么去设置」。
// 所以文案必须同时给出：超了多少（估算）、上限是多少（预算与窗口）、
// 客户端自己能改什么、管理员能改什么。不出现源名/密钥/上游真名。
func (a *App) ctxOverflowReject(est, budget int, b CtxBudget) string {
	winTxt := "未知"
	if b.Window != nil {
		winTxt = itoa(*b.Window)
	}
	return fmt.Sprintf(
		"请求上下文约 %d token，超过该模型可用输入上限 %d token（窗口 %s，已为输出预留 %d token）。"+
			"网关默认不做静默裁剪，请缩短对话历史或减少粘贴内容后重试；"+
			"若确实需要这么长的输入，请改用上下文窗口更大的模型；"+
			"或请管理员在后台「系统设置 → 质量保障」开启「接受降智（超限自动裁剪）」，"+
			"由网关按完整轮次裁掉最早的历史后放行（回答质量会下降）。",
		est, budget, winTxt, b.Reserve)
}
