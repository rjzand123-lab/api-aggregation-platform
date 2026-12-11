// 密钥档位与权限模型。
// 豁免：206 行（200 目标线之上，240 死线之下）。原因：TierName / TierEffective / KeyMaskAllowsTier / KeyTypeAllowsTier / RelayProtocols 是同一份档位权限规则的唯一收口（模型列表、选源、备源、用户端列表都经它），拆开等于把「唯一收口」变成多处。
// 已确认：无重复代码（check-duplicates.sh 已跑，本文件无真重复函数）、职责单一、无法按子流程继续拆。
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

// TierRelay 源档位的**历史值** 4（已废弃，仅用于兼容存量数据）
//
// **2026-12-03 废弃**：源档位只有 0/1/2/3 四档
//
//	0 初级（后续的免费档） / 1 中级 / 2 高级 / 3 最高
//
// 「反代」不再是第五个档位——反代渠道就是普通源，档位由管理员照常选
// （通常选 3 最高）。历史上它是 tier=4 的特例，2026-11-27 起权限已等同
// 最高档（见 TierEffective），2026-12-03 起连这个值本身也停用：
// 新建/编辑源时前端只提供 0..3，后端把 4 夹紧成 3，存量数据由
// MigrateTierRelayToMax 一次性改写。
//
// 本常量保留的唯一用途：让「读老数据」的代码还能认出 4，
// 并把它按 3 处理（TierEffective）。**不要在新代码里写 tier=4。**
const TierRelay = 4

// TierMax 源档位的最大值（合法范围 0..TierMax）
//
// 用于入参夹紧与前端选项生成。**不含** TierRelay——那是历史值，
// 不再是可写入的合法档位。
const TierMax = 3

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
// 充值/按量付费这类计费概念混淆。
//
// **2026-12-03 再变更**：反代不再是独立档位，「最高（反代）」这个名字
// 也随之取消。源档位只有 0/1/2/3，历史值 4 一律按 3 展示。
//
// 数值未变 → api_sources.tier、client_keys.key_tiers 等存量数据**无需迁移**。
//
// **2026-11-27 再次校准（需求方明确口径）**：
//
//	源档位只有 0/1/2/3 四档：初级 / 中级 / 高级 / 最高
//	反代渠道在权限与展示上都**等于最高**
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
		// 历史值：反代渠道曾独立成档，现已并入最高档（2026-12-03）。
		// 展示上直接按最高档输出，不再出现「最高（反代）」这个第五档名字——
		// 界面上不该存在一个用户无法选择的档位名。
		return "最高"
	}
	return "未知"
}

// TierEffective 档位归一到「等级档」——把历史值 4 折算成最高档。
//
// **2026-12-03 后本函数只剩兼容用途**：新数据里不会再出现 tier=4
// （入参夹紧 + 迁移改写），保留它是为了让存量行在迁移前也能正确计费。
// 新代码不需要主动调用它。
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
// **2026-12-03 变更**：档位值本身也不再保留 4——迁移把存量源改写成 3，
// 新建/编辑时 4 被夹紧成 3。本函数因此只在「迁移尚未跑完」的窗口里
// 还有实际作用，之后就是纯粹的防御性代码。
//
// 之所以不删：迁移是启动时跑的，而启动顺序无法保证「迁移先于第一个请求」；
// 且回滚到旧版本时库里可能重新出现 4。留着零成本。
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
// 与 PHP 的 common/relay.php relay_protocols() 保持一致
//
// 2026-12-11：本表**必须保留全部八套**，即使前台只允许新增四套。
// 它决定「这条源算不算反代源」，一旦删项，存量源保存时会被
// sourcemanage_normalize.go 归一成 openai，历史渠道当场改坏。
// 「只让新建/授权四套」的收敛在 RelayProtocolList() 与 httpsrv 元数据表里做。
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
