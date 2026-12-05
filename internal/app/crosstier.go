// 跨档倍率：用户调用「高于自己等级」的档位时的加价系数（2026-11-27）。
//
// **2026-11-27 修订：等级折扣已废弃，本文件是唯一的计价倍率来源。**
//
// 旧体系（初级原价、越高越便宜 9/8/7 折）已停用：它默认「只能调自己等级的
// 模型」，折扣是对「升级后才能用」的补偿。现在的口径相反——任何等级都能调
// 任意档位，超出部分按跨档数加价，所以基准必须是「不跨档 = 原价 1.0」。
// usergrant/level.go 的折扣表已同步归零，本文件不再与它相乘。
//
//	最终价 = 原价 × 跨档倍率
//
// 唯一的例外是「额度包扣费模式」（DeductMode）：它仍会先作用于原价，
// 但跨档加价那部分不参与打折，见 combineCrossTierAndDiscount。
//
// 举例：初级用户调用最高档模型（跨 3 档）→ ×2.0。
// 同一用户调用初级档模型（不跨档）→ ×1.0，不享受也不承受任何倍率。
//
// 倍率只由「跨了几档」决定，与具体档位组合无关。这样只需一个长度 4 的
// 数组，规则统一、不会漏档；也不存在「初级→高级」和「中级→最高」这种
// 同为跨 2 档却取值不同的特例。
package app

// crossTierFactors 跨档数 → 价格倍率（**2026-12-05 恢复**）
//
// 下标 = 跨了几档（0..3），值 = 价格倍率。
//
// ## 为什么恢复（需求方 2026-12-05 原话）
//
// 「免费用户用高级别的要么按量付费多倍花费，要么走额度包；我们从档位
// 上面下手，直接赚一波肥的，他想要赚回来就必须超过这个使用价格」。
//
// ## 与 2026-12-04 那次取消的关系
//
// 上次取消的理由是**价格歧视**：同一个模型，免费用户 ×2.0、付费用户 ×1.0，
// 用户能看出「这不是成本，是逼我买包」。那个判断在当时是对的——因为
// 当时的基准是 users.level，而 level 只有 0/1，所谓「免费 vs 付费」
// 就是「没付钱 vs 付了钱」，确实是身份歧视。
//
// 现在的基准换成了**密钥生效档位**（0..3），倍率表达的不再是
// 「你穷所以你贵」，而是「你调的这一档比你手上那一档贵」——
// 这是**产品差异**，用户可以靠「买更高档位的包」把它消掉，
// 而且档位是明码标价的商品。可购买的身份差异不是歧视。
//
// ## 取值依据
//
// 1.0 / 1.3 / 1.6 / 2.0：与旧表一致，用户端文档页与倍率说明表
// （CrossTierFactorTable）不用改口径。跨 3 档 ×2.0 意味着
// 「初级密钥调最高档源」付双倍——这就是档位包的卖点。
var crossTierFactors = []float64{1.0, 1.3, 1.6, 2.0}

// CrossTierFactor 某用户等级调用某档位时的跨档倍率
//
// 只算**向上跨档**：向下调用（最高级用户调初级模型）永远 1.0——
// 那本来就在他的权限内，不该因为「档位低」而被加价（更不该被减免）。
//
// 参数越界一律回落 1.0：倍率是直接乘在钱上的，
// 出错方向必须是「不多收」而不是「少收」？——不，这里反过来：
// 回落 1.0 等于原价，既不多收也不少收，是唯一安全的默认值。
func CrossTierFactor(userLevel, targetTier int) float64 {
	// 负等级是脏数据（users.level 有 unsigned 约束，正常不可能为负）。
	// 若不拦，level=-1 + tier=0 会算出 span=1，把「权限内调用」误判成
	// 跨档加价 1.3——这是会真扣钱的错误，必须显式拒绝而不是靠算术兜住。
	if userLevel < 0 || targetTier < 0 {
		return 1.0
	}
	span := targetTier - userLevel
	if span <= 0 {
		// 向下调用或同级调用：原价。不减免也不加价。
		return 1.0
	}
	if span >= len(crossTierFactors) {
		span = len(crossTierFactors) - 1
	}
	return crossTierFactors[span]
}

// crossTierMinDiscount 跨档调用时，折扣系数的下限
//
// 为什么需要它：额外额度包有三种扣费模式，其中 DeductFree 的系数是 **0**
// （完全不扣钱）。若直接相乘：
//
//	charged = 原价 × 0（额度包免费） × 1.6（跨档倍率） = 0
//
// 跨档倍率被彻底抵消，「越级要加价」的规则对发过额度包的用户完全失效。
// 这不是理论问题——管理员给初级用户发一份免费额度包让他用高级档，
// 正是这个需求最典型的场景。
//
// 取 0.1 而不是别的值：既保留「额度包确实很划算」的体感（打 1 折），
// 又不让平台白送。0 是唯一不可接受的值，因为它让倍率失效。
const crossTierMinDiscount = 0.1

// combineCrossTierAndDiscount 合并「折扣系数」与「跨档倍率」
//
// 需求选择（方案 A）：**倍率优先**——额度包的免费/半价只作用于基础价，
// 跨档加价部分不受折扣影响。
//
// 具体规则：
//
//	不跨档（crossFactor == 1.0）→ 直接返回 discount，行为与改造前完全一致
//	跨档                          → discount 先抬到 [0.1, 1.0] 区间再相乘
//
// 为什么「不跨档时完全不动」至关重要：额度包「不扣余额」是既有功能，
// 大量存量用户正在用。若无条件套 0.1 下限，这些人调自己权限内的模型
// 会突然开始扣钱——属于破坏性变更，且用户完全无法理解。
// 只在跨档这条新路径上收紧，才不碰存量语义。
//
// discount 大于 1 时压到 1：折扣系数语义上不该加价，
// 真正的加价由 crossFactor 承担，两者职责不混。
func combineCrossTierAndDiscount(discount, crossFactor float64) float64 {
	if crossFactor <= 1.0 {
		// 不跨档（含向下调用、反代档、脏数据兜底）：折扣原样生效
		return discount
	}
	if discount > 1 {
		discount = 1
	}
	if discount < crossTierMinDiscount {
		discount = crossTierMinDiscount
	}
	return discount * crossFactor
}

// CrossTierFactorFor 本次请求的跨档倍率（从 Client + 实际源推导）
//
// 这是计费链路的唯一入口，BillingCharge 调它。
//
// 取值的两个来源：
//
//	用户等级 → c.User["level"]（超级密钥 c.User=nil → 1.0）
//	目标档位 → 实际使用的源（sourceID）的 api_sources.tier
//
// 为什么必须看实际源而不是请求里的模型名：同一模型名可能同时存在于
// 多个档位的源上（family 模式），只看模型名无法判断这次到底调的是
// 哪一档的配额，跨了几档也就无从谈起。看实际源则精确到「这次真的
// 用了最高档的上游」。
//
// 失败一律返回 1.0（原价）：倍率直接乘在钱上，任何取不到值的情况
// 都不该凭空加价或减价。
func (a *App) CrossTierFactorFor(c *Client, sourceID int) float64 {
	if c == nil {
		return 1.0
	}
	if sourceID <= 0 {
		return 1.0
	}
	src := a.SourceByID(sourceID)
	if src == nil {
		return 1.0
	}
	tier := intOf(src, "tier")
	return CrossTierFactor(ClientTierLevel(c), tier)
}

// ClientTierLevel 该密钥当前生效的档位序号（0..3），**跨档倍率的基准**
//
// ## 为什么不再用 users.level（2026-12-05 改造）
//
// users.level 已经压成两级（0 免费 / 1 付费），拿它当基准时
// 「跨 1 档」和「跨 2 档」之外根本不存在第三、第四档：
//
//	免费 level=0 → 调 tier3 是跨 3 档 ×2.0
//	付费 level=1 → 调 tier3 还是跨 2 档 ×1.6
//
// 于是「中级 / 高级 / 最高」这三个档位在计价上完全不可区分，
// 档位包也就失去了卖点——用户只要变成付费（买一次最便宜的包），
// 基准就永久固定在 1，之后再也没有升级空间。
//
// ## 为什么是 EffectiveTierMask
//
// 它已经包含「密钥勾选 | 有效额度包档位」（见 auth_part2.go 的 buildClient），
// 而额度包档位在包过期/用尽时会自动回落为 0——所以拿它当基准，
// **买档位包 = 临时提高基准 = 免掉跨档加价，包用完自动恢复加价**。
// 这正是「档位包可以反复卖」的实现基础，不需要额外的降级逻辑。
//
// ## 为什么用 SingleTierOf 而不是自己取最高位
//
// 一把密钥只属于一个档位（SingleTierMask 的单档位收敛，见 keytier_single.go），
// 但历史数据可能有多个位。SingleTierOf 已经实现了「取最高档」，
// 两处口径必须一致，否则「密钥显示最高档、计费按初级算」这类错位会回来。
//
// 超级密钥（无绑定用户）没有额度概念：KeyTierMask 对 key_type=NULL 返回 15，
// SingleTierOf(15)=3，即顶格、永不跨档，与旧行为一致。
func ClientTierLevel(c *Client) int {
	if c == nil {
		return 0
	}
	return SingleTierOf(c.EffectiveTierMask)
}

// CrossTierFactorTable / crossTierLabel / formatOneDecimal / itoaSafe
// 已拆到 crosstier_doc.go（展示层与计费层分离）。
