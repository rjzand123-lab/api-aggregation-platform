// 密钥档位与权限模型。
// 详细决策记录已移入知识库与提交说明。
package app

// KEYTYPERELAY 反代密钥类型
const KEYTypeRelay = 6

// TierExclusiveBit 密钥档位「专享」在掩码中的位（2026-11-27 新增）
// 详细决策记录已移入知识库与提交说明。
const TierExclusiveBit = 1 << 4 // 16

// TierMaskUserEditable 密钥档位里「用户可勾选」的位（bit0-3）
//
// 专享位（bit4）刻意不在内：它由贡献者身份自动派生，可勾就等于
// 让任何人都能给自己发一份「专享」权限。
const TierMaskUserEditable = 0x0F

// TierRelay 源档位的**历史值** 4（已废弃，仅用于兼容存量数据）
// 详细决策记录已移入知识库与提交说明。
const TierRelay = 4

// TierMax 源档位的最大值（合法范围 0..TierMax）
//
// 用于入参夹紧与前端选项生成。**不含** TierRelay——那是历史值，
// 不再是可写入的合法档位。
const TierMax = 3

// TierName 档位展示名（含反代）
// 详细决策记录已移入知识库与提交说明。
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
		// 历史值：反代渠道曾独立成档，现已并入最高档（2026-12-03）。
		// 展示上直接按最高档输出，不再出现「最高（反代）」这个第五档名字——
		// 界面上不该存在一个用户无法选择的档位名。
		return "最高"
	}
	return "未知"
}

// TierEffective 档位归一到「等级档」——把历史值 4 折算成最高档。
// 详细决策记录已移入知识库与提交说明。
func TierEffective(tier int) int {
	if tier == TierRelay {
		return 3
	}
	return tier
}

// KeyMaskAllowsTier 掩码是否允许指定 tier
// 详细决策记录已移入知识库与提交说明。
func KeyMaskAllowsTier(mask, tier int) bool {
	// 上限仍是 TierRelay(4) 而不是 TierMax(3)：这是**读取**路径，
	// 存量数据里还有 tier=4 的源，必须能被正确判定（归一成 3）。
	// 写入路径才用 TierMax 夹紧。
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
// 详细决策记录已移入知识库与提交说明。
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
		"alipay":     true,
	}
}

// ---- 合并自 tiers_part2.go ----

// 本文件由 tiers.go 按职责拆分而来（原文件超 200 行硬上限）。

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
