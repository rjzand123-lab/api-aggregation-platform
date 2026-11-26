// 测试路径专用的两个薄封装（app 包内部使用）。
//
// 为什么需要它们：线上真实请求走 ProxyWithFailover，它包含选源、换密钥、
// 会话绑定、冷却标记等一整套状态机。管理端「测试」只需要**其中一步**——
// 用指定的那一把凭据发一次请求——若直接复用 ProxyWithFailover，
// 会连带改动线上路由状态（冷却、绑定），这正是测试不该做的事。
//
// 因此这里只暴露两个最小能力：
//   AttemptOnce     走与线上**同一个** attempt 出口（含 sendAndRepair /
//                   _key_id 注入 / 400 降级），但不换源不换密钥
//   BillingCostOnly 只按费率算金额（不写余额流水、不扣用户钱包）
//
// 关联：source_test_pipeline.go（调用方）、failover_part5.go（attempt 定义）、
// failover_attempt_part2.go（sendAndRepair 定义）。
package app

import "context"

// AttemptOnce 用指定密钥与请求体发一次上游请求
//
// 与线上一致的部分：字段预剥离（PreStripKnownFields）、_key_id 注入、
// 400 时的两级修复重试（sendAndRepair）——这三条正是「线上能通、测试报 400」
// 的根因所在，测试必须与线上走同一条腿才可信。
//
// 与线上不同的部分（有意为之）：不换源、不换密钥、不写冷却、不动会话绑定。
// 测试的目的是判断「这一行本身能不能用」，自动换到别的密钥会掩盖问题。
func (a *App) AttemptOnce(ctx context.Context, src, sk map[string]any, keyPlain string, body map[string]any, stream bool) *AttemptResult {
	if ctx == nil {
		ctx = context.Background()
	}
	clientModel := strOf(body, "model")
	return a.sendAndRepair(ctx, src, sk, keyPlain, body, stream, clientModel)
}

// BillingCostOnly 只算金额，不落任何账
//
// 与 BillingCharge 的区别：后者会写 balance_logs、累加 client_keys.quota_used
// 并消耗额外额度。管理端的测试请求不属于任何用户，绝不能触发扣款，
// 但日志里记一个金额对排查仍有价值（能看出「这次测试烧了多少钱」）。
func (a *App) BillingCostOnly(sourceID int, model string, tokens Usage) float64 {
	price := a.BillingPrice(sourceID, model)
	if price == nil {
		return 0
	}
	return BillingCost(price, BillingTokens{
		Prompt:     tokens.Prompt,
		Completion: tokens.Completion,
		Cached:     tokens.Cached,
	})
}
