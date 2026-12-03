// 档位掩码的可读文案（从 grant.go 拆出，原文件超 200 行硬上限）。
//
// 单独成文件的理由：这是**纯展示**逻辑，与额度判定（过期/用尽/回落）完全无关，
// 却因为要写清「档位改名史」而占掉大量行数。拆开后 grant.go 只留判定，
// 改文案不会再挤占核心逻辑的空间。
package usergrant

import "strings"

// TierNames 档位展示名（与 app.TierName 保持一致，避免循环引用故本地保留一份）
//
// 2026-11-27 校准：源档位只有 0-3 四档 → 初级/中级/高级/最高。
// 原名「专享」是错位的——它让人以为是第五档特权，实际就是最高档；
// 反代渠道（api_sources.tier=4）在权限与倍率上等同最高档。
//
// 必须与 app.TierName 的 0..3 逐字一致，否则后台与用户端会出现两套名字。
var tierNames = []string{"初级", "中级", "高级", "最高"}

// RelayBit 额外额度里「反代」在掩码中的位
//
// **2026-11-27 变更：bit4 → bit3（最高档）**
//
// 需求原话：「最高已经等于反代了」。既然反代渠道在权限与倍率上都等同最高档
// （见 app.TierEffective），额度包里再留一个独立的「反代」位就是重复授权：
// 发一份「最高档额度」本该同时解锁反代渠道，用两个位反而会出现
// 「发了最高档额度却解锁不了反代」的错位。
//
// bit4 已腾给**专享档**（见 app.TierExclusiveBit）：专享由贡献者身份派生，
// 与额度包无关，因此额度里不再有 bit4 的合法值。
//
// 与 app.TierRelayBit 的对应关系已断开（那个常量仍为 bit4，但语义已变），
// 这里本地定义是因为 usergrant 包不能 import app（会循环引用）。
const RelayBit = 1 << 3

// TierMaskMaxTier 额度包可授予的最高档位序号（bit0-3 四档，3 = 最高）
//
// 与 app.GrantMaskAll（15）一致，本地重复一份是因为本包不能 import app
// （会循环引用）。bit4 是专享位，由贡献者身份派生，额度里不允许出现，
// 因此档位序号的合法上界就是 3（见 grantset_tier.go 的 MaskMaxTier）。
const TierMaskMaxTier = 3

// MaskTierNames 把档位掩码转成可读文案，如 6 → "中级+高级"
//
// **2026-11-27 变更**：不再单独输出「反代」。
//
// 反代已等同最高档（RelayBit 现在就是 bit3），若仍追加一个「反代」后缀，
// mask=8 会同时输出「最高」和「反代」，同一位被念成两个档位。
// 现在最高档本身就是「可用最高档模型，含反代渠道」。
func MaskTierNames(mask int) string {
	out := make([]string, 0, 4)
	for t := 0; t < len(tierNames); t++ {
		if mask&(1<<uint(t)) != 0 {
			out = append(out, tierNames[t])
		}
	}
	if len(out) == 0 {
		return "无"
	}
	return strings.Join(out, "+")
}
