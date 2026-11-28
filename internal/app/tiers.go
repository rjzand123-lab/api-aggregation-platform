// 密钥档位与权限模型。
//
// 严格对齐 PHP 侧 common/users.php 与 common/source-perms.php 的语义：
//
//	key_type: 0=免费 1=中等 2=高级 3=通用 4=付费 5=全权限 6=反代 NULL=超级密钥
//	tier:     0=免费 1=中等 2=高级 3=付费
//	key_tiers: 位掩码（bit0=免费 bit1=中等 bit2=高级 bit3=付费），新库优先于 key_type
//
// 这套规则是全站权限的唯一收口：模型列表、选源、备源、用户端源列表都经过它。
// 只要这里判对，四处行为自动一致。
package app

// KEYTYPERELAY 反代密钥类型
const KEYTypeRelay = 6

// TierExclusiveBit 密钥档位「专享」在掩码中的位（2026-11-27 新增）
//
// 需求原话：「密钥设置档位按理来说不应该只有：初级，中级，高级，最高，专享
// （专享是给他们贡献的，而且是自动绑定）」。
//
// ## 语义
//
// 专享 = 该密钥**可调用自己贡献的上游账号**。它不是一个「更贵的档位」，
// 而是「这条通道属于我」的标记：
//
//	来源   → source_key_owners 里该用户生效中的归属（见 keyowner.go）
//	点亮   → 由用户身份 users.is_contributor 派生，**运行时自动叠加**
//	取消   → 用户不能手动勾掉（贡献还在就有，贡献没了自动消失）
//
// ## 为什么取 bit4
//
// 四个模型档位占 bit0-3，专享是第五个「档位」，按位序取 bit4=16 最自然。
//
// **bit4 此前是「反代额度位」（见 grantbridge.go 的 TierRelayBit）**，现已腾空：
// 反代渠道自 2026-11-27 起等同最高档（TierEffective 把 tier=4 折成 3），
// 访问权由 bit3 放行，反代不再需要独立位。
//
// 存量数据已核对：user_extra_grant_batches 里没有任何 tier_mask 含 bit4 的行，
// 因此这次语义改配**不需要数据迁移**。
//
// ## 为什么不写进 client_keys.key_tiers
//
// 专享是「用户身份的投影」而不是「密钥的固有属性」：
//   - 写库就要在贡献解除时回头清理每把密钥，漏一把就留下永久脏权限
//   - 贡献状态本来每次请求都要读（buildClient），顺手派生零额外成本
//
// 所以运行时掩码里会有这一位，库里不会。前端据此展示但**不提供勾选框**。
const TierExclusiveBit = 1 << 4 // 16

// TierMaskUserEditable 密钥档位里「用户可勾选」的位（bit0-3）
//
// 专享位（bit4）刻意不在内：它由贡献者身份自动派生，可勾就等于
// 让任何人都能给自己发一份「专享」权限。
const TierMaskUserEditable = 0x0F

// TierRelay 源档位「反代」（2026-11-23 新增，需求第 5 条）
//
// 背景：模型分类（api_sources.tier）原来只有 0/1/2/3（免费/中等/高级/付费），
// 而反代渠道的来源判定只看 protocol（IsRelaySource）。管理员提出：
// 「反代渠道的编辑弹窗里为什么有个模型分类？既然都反代了不该走反代吗」
// —— 这暴露了档位与「反代」是两个正交维度，却被混在一个下拉里。
//
// 现在给下拉补上「反代」这一项，语义：
//
//	tier=4 → 该源只对反代密钥（key_type=6）/全权限（5）/超级密钥（nil）开放
//
// 注意：反代**协议**的源（protocol=trae 等）即使 tier=0..3，仍按 IsRelaySource
// 走反代权限（既有行为不变，避免把已上线的反代渠道改成对所有密钥开放）。
// 也就是说本常量只**新增**一种「按档位声明为反代」的途径，不改变原有语义。
const TierRelay = 4

// TierName 档位展示名（含反代）
//
// 2026-11-27 更名（**只改文案，数值语义完全不变**）：
//
//	0 免费 → 初级
//	1 中等 → 中级
//	2 高级 → 高级
//	3 付费 → 最高
//	4 反代 → 最高
//
// 为什么「付费」改叫「最高」：源档位第 4 档就是最高档，「付费」会与
// 充值/按量付费这类计费概念混淆；反代（tier=4）展示为「最高（反代）」，
// 权限等同最高但保留来源标记。
//
// 数值未变 → api_sources.tier、client_keys.key_tiers 等存量数据**无需迁移**。
//
// **2026-11-27 再次校准（需求方明确口径）**：
//
//	源档位只有 0/1/2/3 四档：初级 / 中级 / 高级 / 最高
//	反代渠道（tier=4）在权限与展示上都**等于最高**
//
// 上一版把 3 档叫「专享」、4 档叫「最高」是错位的：那让「源」出现了第五档，
// 而「专享」本该只属于**密钥档位**（贡献后自动绑定自己所贡献账号的那一把，
// 前端 KeyTiers.TIERS = 初级/中级/高级/专享，与源档位是两套名字）。
//
// 注意：本函数只用于**源**档位展示（唯一调用点是 keyowner.go 的 tier_name）。
// 密钥档位的展示由前端 KeyTiers.TIERS 独立维护，不要混用。
func TierName(tier int) string {
	switch tier {
	case 0:
		return "初级"
	case 1:
		return "中级"
	case 2:
		return "高级"
	case 3:
		return "最高"
	case TierRelay:
		// 反代渠道 = 最高档（权限上等同），展示上保留来源标记便于运维区分
		return "最高（反代）"
	}
	return "未知"
}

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

// TierEffective 档位归一到「等级档」——把反代渠道折算成最高档（2026-11-27）。
//
// 需求原话：「反代渠道现在等于最高等级的……根据密钥所对应的账号等级，
// 去换算那个阶梯式跨等级消费」。
//
// 也就是说：反代渠道（tier=4）不再是「第五档特权」，它就是**最高档**
// （tier=3）的一种渠道形态。凡是要算「跨了几档、该乘多少倍率」的地方，
// 都必须先经本函数归一，否则：
//
//	初级用户调反代渠道 → tier=4 - level=0 = 跨 4 档 → 越界取末项，
//	与「反代=最高」的实际语义（跨 3 档 ×2.0）不一致，且看不出规律。
//
// 档位值本身**不改**（api_sources.tier 保持 4）：那一位还承担
// 「这是反代渠道」的来源标记（列表归类、账号/积分机制都靠它），
// 抹掉会丢信息。只在这里做「计费与权限口径」的归一。
func TierEffective(tier int) int {
	if tier == TierRelay {
		return 3
	}
	return tier
}

// KeyMaskAllowsTier 掩码是否允许指定 tier
//
// **2026-11-27 修正**：反代渠道（tier=4）现在由「最高档位」（掩码 bit3）
// 放行，不再是位掩码之外的特例。
//
// 需求：「初级也可以调用，但是是走阶梯的……反正我们有倍率在那儿」——
// 权限不再由「是不是反代密钥」拦，而是「想用就多花钱」（跨档倍率）。
// 因此勾了「最高」的密钥（bit3）即可访问反代渠道，初级密钥勾上最高
// 也能调，只是按 ×2.0 计费。
//
// 安全边界不变：余额不足仍由 billing_enforce 在计费处拦截。
func KeyMaskAllowsTier(mask, tier int) bool {
	if tier < 0 || tier > TierRelay {
		return false
	}
	return mask&(1<<uint(TierEffective(tier))) != 0
}

// KeyTypeAllowsTier 密钥类型可访问的源 tier（严格对应）
// nil=超级密钥 / 5=全权限 可跨全档位；3=通用 仅 tier<=2；4=付费 仅 tier=3
func KeyTypeAllowsTier(keyType *int, tier int) bool {
	if keyType == nil || *keyType == 5 {
		return true
	}
	switch *keyType {
	case 3:
		return tier <= 2
	case 4:
		return tier == 3
	}
	return *keyType == tier
}

// RelayProtocols 反代协议集合（这些 protocol 的源属于「反代源」）
// 与 PHP 的 common/relay.php relay_protocols() 保持一致
func RelayProtocols() map[string]bool {
	return map[string]bool{
		"trae":       true,
		"kiro":       true,
		"workbuddy":  true,
		"gemini-cli": true,
		"qoder":      true,
		"qwen-code":  true,
		"iflow":      true,
		"doubao":     true,
	}
}

// IsRelaySource 某源是否反代源
func IsRelaySource(src map[string]any) bool {
	p, _ := src["protocol"].(string)
	return RelayProtocols()[p]
}
