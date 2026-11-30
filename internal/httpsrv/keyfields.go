// 密钥新字段的入参解析（rpm_limit / trim_accept）。
//
// 抽成独立文件而不是内联：后台 adminkeys.go 与用户端 userapi_part5.go
// 都要解析这两个字段，口径必须一致（否则同一份前端表单在两个入口
// 存出不同的值）。两处复用即提取，符合项目「复用 2 处以上才提取」的约定。
package httpsrv

// keyRPMLimit 解析每分钟上限
//
// 取值约定：
//
//	缺省 / 0  → 按用户等级默认值（不写死，存 0 表示「跟随等级」）
//	-1        → 明确不限
//	>0        → 该密钥的专属上限
//
// 负数只接受 -1，其余负数一律归 0（跟随等级）：避免脏入参造出
// 「负上限」这种既不是不限也不是限定的中间态。
func keyRPMLimit(body map[string]any) int {
	// 2026-11-30 合并：密钥级限速下线，一律写「跟随等级默认」。
	// 前端已不再提交该字段；这里固定返回 0，保证老表单/老脚本传值也不生效。
	_ = body
	return 0
}

// keyTrimAccept 解析超长处置开关
//
// 三态（与 client_keys.trim_accept 一致）：
//
//	-1 → 跟随全局 settings.context_trim_accept（默认）
//	 0 → 该密钥明确拒绝裁剪
//	 1 → 该密钥明确接受裁剪
//
// 其他值一律归 -1（跟随全局），不让脏值把用户锁死在某一档。
func keyTrimAccept(body map[string]any) int {
	// 2026-11-30 合并：超长处置只剩系统设置一处，密钥一律「跟随全局」。
	_ = body
	return -1
}
