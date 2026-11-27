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

// crossTierFactors 跨档数 → 价格倍率（索引即跨档数，越界回落 1.0）
//
//	0 档（不跨档） 1.0 原价
//	1 档          1.3
//	2 档          1.6
//	3 档          2.0
//
// 单调递增且方向为「越级越多越贵」，与「等级越高越便宜」的折扣方向相反，
// 两者相乘才是用户实际看到的价。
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
	// 反代档（TierRelay=4）**等于最高档**（2026-11-27 修正）：
	// 归一后按 tier=3 参与跨档计算，而不是直接返回 1.0。
	//
	// 旧实现这里 return 1.0，理由是「反代走另一套权限体系」。但需求已明确
	// 「反代渠道现在等于最高等级的……初级也可以调用，但是是走阶梯的，
	// 反正我们有倍率在那儿」——初级用户调反代渠道应当按「跨 3 档 ×2.0」
	// 计费，而不是白拿原价。这也是「勾了最高就能调反代」这条权限放开
	// 的前提：权限放开了，计价必须跟上。
	span := TierEffective(targetTier) - userLevel
	if span <= 0 {
		return 1.0
	}
	if span >= len(crossTierFactors) {
		// 理论上不会发生（档位只有 0..3、等级只有 0..3，最多跨 3 档），
		// 但脏数据可能造出更极端的值。取数组末项（最高倍率）而不是 1.0：
		// 宁可多收也不要让异常值变成免费通道。
		return crossTierFactors[len(crossTierFactors)-1]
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
	if c == nil || c.User == nil {
		// 超级密钥（无绑定用户）：视为顶格，不跨档
		return 1.0
	}
	if sourceID <= 0 {
		return 1.0
	}
	src := a.SourceByID(sourceID)
	if src == nil {
		return 1.0
	}
	level := intOf(c.User, "level")
	tier := intOf(src, "tier")
	return CrossTierFactor(level, tier)
}

// CrossTierFactorTable 倍率表的可读说明（供用户端文档展示）
//
// 返回形如 [{"span":0,"factor":1.0,"label":"原价"}, ...]，
// 避免前端硬编码一份会与后端漂移的数值。
func CrossTierFactorTable() []map[string]any {
	out := make([]map[string]any, 0, len(crossTierFactors))
	for span, f := range crossTierFactors {
		out = append(out, map[string]any{
			"span":   span,
			"factor": f,
			"label":  crossTierLabel(f),
		})
	}
	return out
}

// crossTierLabel 倍率 → 可读文案（1.0 → "原价"，2.0 → "×2"）
func crossTierLabel(f float64) string {
	if f <= 1 {
		return "原价"
	}
	// 2.0 → "×2"；1.3 → "×1.3"（保留一位小数，与 factorLabel 的「折」区分开）
	if f == float64(int(f)) {
		return "×" + itoaSafe(int(f))
	}
	return "×" + formatOneDecimal(f)
}

// formatOneDecimal 一位小数格式化（如 1.3）
func formatOneDecimal(v float64) string {
	whole := int(v)
	frac := int((v-float64(whole))*10 + 0.5) // 四舍五入，避免 1.2999 显示成 1.2
	if frac < 0 {
		frac = -frac
	}
	return itoaSafe(whole) + "." + itoaSafe(frac)
}

// itoaSafe 整数转字符串（避免为此引入 strconv 依赖）
func itoaSafe(n int) string {
	if n == 0 {
		return "0"
	}
	neg := n < 0
	if neg {
		n = -n
	}
	var buf [12]byte
	i := len(buf)
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	if neg {
		i--
		buf[i] = '-'
	}
	return string(buf[i:])
}
