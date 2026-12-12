// 挂起期间的提示文案：只描述状态，不给用户下结论。
package app

import (
	"strings"
)

// 挂起文案一个字都不能沾结论词，这是本文件存在的唯一理由，改动前先读完。
// 判定期出现「破甲/越狱/拦截/违规」式措辞＝替攻击者确认命中，等于把风控规则
// 当探针送出去；万一最终是误判，发出去的话也收不回。文案只描述状态、不下结论。
// 约束由 moderation_pending_test.go 的子串断言锁死，不要放宽。

// moderationPendingDefaultText 默认挂起文案（后台可改，改的是返回值不是常量本身）
const moderationPendingDefaultText = "疑似命中风险模板，正在进行核验，请稍候…"

// moderationPendingReasonRisky 判定为有问题时的短句（人工二次审核后的封禁提示）
const moderationPendingReasonRisky = "本次请求暂未放行，账号调用已暂停，等待人工复核"

// moderationPendingReasonClean 放行后的短句；为空表示不追加任何说明
const moderationPendingReasonClean = ""

// moderationPendingReasonOther 手动传入原因时的占位前缀
const moderationPendingReasonOther = "原因："

// moderationPendingTextOverride 后台可改的文案覆盖值（空串＝用默认值）
var moderationPendingTextOverride string

// ModerationPendingText 挂起期间给用户看的文案（后台可改，先给默认值）。
//
// 切到思考过程 / 非流式首句都走这一个函数，避免两处文案漂移。
func ModerationPendingText() string {
	if s := strings.TrimSpace(moderationPendingTextOverride); s != "" {
		return s
	}
	return moderationPendingDefaultText
}

// SetModerationPendingText 后台改文案的入口（传空串恢复默认）
//
// 不做「干净性」校验：后台文案是运维自己写的，跑偏了是运维责任；
// 但默认值与判定期文案由测试锁住，避免有人顺手写成定性说法。
func SetModerationPendingText(s string) {
	moderationPendingTextOverride = strings.TrimSpace(s)
}

// ModerationPendingReasonText 判定结论的原因（给后台与用户看的短句）。
//
// 只有判定**已出结果**时才调用本函数；why 是后台记录用的补充说明，
// 不拼进面向用户的默认结论句（后台字段与用户可见文案分开，防止细节外泄）。
func ModerationPendingReasonText(risky bool, why string) string {
	if risky {
		return moderationPendingReasonRisky
	}
	if s := strings.TrimSpace(why); s != "" {
		return moderationPendingReasonOther + s
	}
	return moderationPendingReasonClean
}
