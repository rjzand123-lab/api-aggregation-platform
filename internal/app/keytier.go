// 密钥档位掩码的读取与推导（从 tiers.go 拆出，原文件超 200 行目标线）。
//
// 本文件回答一个问题：**一把密钥声明了哪些档位**。
//
// 两条来源，优先级从高到低：
//
//	key_tiers 列（新）  —— 位掩码，bit0..3 = 初级/中级/高级/最高
//	key_type  列（旧）  —— PHP 时代的单值，仅在 key_tiers 为空时兜底
//
// 注意这里算出来的是**密钥声明**，不是**运行时生效**：
// 额度包叠加、锁定开关、专享位都在 buildClient 里另算（见 auth_part2.go）。
// 直接拿本文件的结果做权限判定会漏掉额度包与锁定语义。
package app
// KeyTierLocked 该密钥是否「显式锁定档位」（2026-11-26 新增）
//
// 语义（见 auth_part2.go 的 buildClient 与 migrate.go 的 tier_locked 迁移）：
//
//	true  → 用户主动限制这把密钥只能用 key_tiers 里的档位，运行时严格相与
//	false → 密钥跟随用户等级 + 额外额度，管理员发额度后立即生效
//
// 默认 false（列默认值 0），所以历史密钥无需迁移即自动获得「额度跟随」行为；
// 想保留「免费专用密钥」的用户在密钥设置里勾一下即可变 true。
//
// 容错：列不存在（老库未迁移）时按 false 处理 —— 宁可放宽也不要因为
// 缺列让所有密钥突然收窄权限（那是更严重的故障方向）。
func keyTierLocked(key map[string]any) bool {
	v, ok := key["tier_locked"]
	if !ok || v == nil {
		return false
	}
	if s, ok := v.(string); ok {
		return atoiSafe(s) != 0
	}
	return intOf(key, "tier_locked") != 0
}

// KeyTierMask 从密钥行取可调用档位掩码
// 旧行/未迁移按单档位 key_type 推导，保证升级窗口内不误判。
func KeyTierMask(key map[string]any) int {
	// key_tiers 可能是 int64（直接查库）或 float64（经 JSON 缓存往返）——
	// 只判 int64 会让缓存路径静默回退到 key_type，导致权限被缩小（实测：15 → 1）。
	if v, ok := key["key_tiers"]; ok && v != nil {
		if s, ok := v.(string); ok {
			if s != "" {
				return atoiSafe(s)
			}
		} else {
			return intOf(key, "key_tiers")
		}
	}
	kt, exists := key["key_type"]
	if !exists || kt == nil {
		return 15 // 超级密钥：全档位
	}
	n := intOf(key, "key_type")
	if s, ok := kt.(string); ok {
		n = atoiSafe(s)
	}
	switch n {
	case 0:
		return 1
	case 1:
		return 2
	case 2:
		return 4
	case 3:
		return 7
	case 4:
		return 8
	case 5:
		return 15
	case 6:
		return 0
	default:
		return 1
	}
}

// KeyTypeFromMask 档位掩码 → 兼容用 key_type
func KeyTypeFromMask(mask int) int {
	switch mask {
	case 1:
		return 0
	case 2:
		return 1
	case 4:
		return 2
	case 7:
		return 3
	case 8:
		return 4
	case 15:
		return 5
	default:
		return 3
	}
}
