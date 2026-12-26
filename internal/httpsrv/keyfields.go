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
// keyDSHSessionAccept 解析 dsh 随机分配接受度（三态，与 trim_accept 同构）
//
//	-1 → 跟随全局 settings.dsh_session_enforce（默认）
//	 0 → 拒绝（没带会话头就报错）
//	 1 → 接受（放行，走内容指纹兜底）
func keyDSHSessionAccept(body map[string]any) int {
	if v, ok := body["dsh_session_accept"]; ok && v != nil {
		switch appInt(map[string]any{"v": v}, "v") {
		case 0:
			return 0
		case 1:
			return 1
		}
	}
	return -1
}

// keyAutoGenSessionID 解析「客户端未传会话 ID 时是否由平台生成」开关。
//
// 二态（与 client_keys.auto_gen_session_id 一致）：0=否（默认） 1=是。
// 只接受 0/1，其他值一律归 0，避免脏入参意外打开平台生成。
func keyAutoGenSessionID(body map[string]any) int {
	if appInt(body, "auto_gen_session_id") == 1 {
		return 1
	}
	return 0
}

func keyTrimAccept(body map[string]any) int {
	// 2026-11-30：超长处置回到**密钥级**（用户自选），取值收敛为两态：
	//   1  = 接受降智（超长时允许网关裁掉最早的历史后放行）
	//   0  = 不接受（默认，超长直接报错并告知怎么改）
	// 未传时返回 -1，表示「没表态」，判定层按 0 处理（默认不裁）。
	if v, ok := body["trim_accept"]; ok && v != nil {
		if appInt(body, "trim_accept") == 1 {
			return 1
		}
		return 0
	}
	return -1
}
