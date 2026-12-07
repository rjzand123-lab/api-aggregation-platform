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
//   - 开了「接受降智」→ 按完整轮次裁剪后放行；
//   - 窗口未知 → 仍然放行：不知道上限就无从判断，拒绝等于把所有
//     未配置窗口的渠道一刀切掉。
//
// **超限怎么处置只看 context_trim_accept，与 context_guard_mode 无关**
// （2026-11-29 需求）。context_guard_mode 现在只决定「预算怎么算」——
// 保护模式用窗口 60% 的更严预算——不再决定「超了是砍还是拒」。
// 此前写成「平衡/保护模式直接放行裁剪」，等于让开关完全不参与判定：
// 用户的历史被静默砍掉、且照常扣费，故收紧为「一律看开关」。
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
// 判定顺序（2026-11-29 需求：用户按密钥自选）：
//  1. 密钥显式设了 trim_accept（0 或 1）→ 以密钥为准
//  2. 密钥是 -1（跟随全局）→ 看 settings.context_trim_accept
//
// 与 context_guard_mode 完全无关：平衡/保护模式不再自带「允许裁剪」，
// 该模式现在只管「预算怎么算」。
//
// 2026-11-30 合并：「超长内容怎么办」「接受降智」「自动裁剪」是同一件事的
// 三种说法，分散在系统设置与密钥两处，只会出现「全局开、密钥关」这种
// 自相矛盾的状态。现在判定只看系统设置 context_trim_accept 一处。
func (a *App) CtxTrimAllowed(key map[string]any) bool {
	// 三态（与 contextcooldown_test.go / 上方注释一致）：
	//   密钥 trim_accept = 1  → 显式接受，允许裁剪（即使全局关闭）
	//   密钥 trim_accept = 0  → 显式拒绝，不允许（即使全局开启）
	//   密钥 trim_accept = -1 或缺省 → 跟随全局 SettingCtxTrimAccept
	//
	// 2026-12-02 修：旧实现把语义收敛成「只有密钥=1 才允许」，导致全局开关
	// context_trim_accept 完全失效——管理员开了、但用户没逐个密钥设 1 时，
	// 所有超长请求都被拒绝，用户看到的是「模型不行/答不了长文」，而非预期的
	// 自动裁剪放行。恢复三态，让全局开关在「跟随」态下生效。
	if key != nil {
		if v, ok := key["trim_accept"]; ok && v != nil {
			switch intOf(key, "trim_accept") {
			case 1:
				return true
			case 0:
				return false
			}
			// -1 或其它值：跟随全局
		}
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
