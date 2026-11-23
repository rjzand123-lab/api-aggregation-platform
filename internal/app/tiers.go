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
func TierName(tier int) string {
	switch tier {
	case 0:
		return "免费"
	case 1:
		return "中等"
	case 2:
		return "高级"
	case 3:
		return "付费"
	case TierRelay:
		return "反代"
	}
	return "未知"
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

// KeyMaskAllowsTier 掩码是否允许指定 tier
//
// tier=4（反代）不在位掩码的 bit 范围内（掩码只有 bit0-3），
// 因此普通档位掩码**一律不允许**反代档位；反代档位的放行由
// SourceAllowedFor 按密钥类型单独判定（见 TierRelay 注释）。
func KeyMaskAllowsTier(mask, tier int) bool {
	if tier == TierRelay {
		return false
	}
	if tier < 0 || tier > 3 {
		return false
	}
	return mask&(1<<uint(tier)) != 0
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
	}
}

// IsRelaySource 某源是否反代源
func IsRelaySource(src map[string]any) bool {
	p, _ := src["protocol"].(string)
	return RelayProtocols()[p]
}

// atoiSafe 宽松整型解析
func atoiSafe(s string) int {
	n := 0
	neg := false
	started := false
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !started && (c == ' ' || c == '\t') {
			continue
		}
		if !started && c == '-' {
			neg = true
			started = true
			continue
		}
		if c < '0' || c > '9' {
			break
		}
		started = true
		n = n*10 + int(c-'0')
	}
	if neg {
		return -n
	}
	return n
}

// intOf 从 map 取 int（兼容 int64/string/float64）
func intOf(m map[string]any, key string) int {
	v, ok := m[key]
	if !ok || v == nil {
		return 0
	}
	switch x := v.(type) {
	case int64:
		return int(x)
	case int:
		return x
	case float64:
		return int(x)
	case string:
		return atoiSafe(x)
	case []byte:
		return atoiSafe(string(x))
	}
	return 0
}

// strOf 从 map 取 string
func strOf(m map[string]any, key string) string {
	v, ok := m[key]
	if !ok || v == nil {
		return ""
	}
	switch x := v.(type) {
	case string:
		return x
	case []byte:
		return string(x)
	}
	return ""
}

// intPtrOf 取可空 int（NULL 返回 nil，对应超级密钥/未绑定用户）
func intPtrOf(m map[string]any, key string) *int {
	v, ok := m[key]
	if !ok || v == nil {
		return nil
	}
	n := intOf(m, key)
	return &n
}
