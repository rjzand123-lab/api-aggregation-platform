// 新建密钥时的档位与类型计算（从 userapi_part5.go 拆出）。
//
// 拆分理由：userapi_part5.go 承载「密钥列表 / 建密钥」两个路由处理器，
// 而本函数是**纯权限计算**（无 IO、无 session 依赖），被建密钥与改档位
// 两处共用。混在处理器文件里既让文件逼近 200 行目标线，也让人误以为
// 它是某个路由的私有逻辑。
//
// 这个函数是「谁能拿到哪些档位」的唯一入口，改动它等于改商业模式，
// 因此单独成文件、单独可审。
package httpsrv

import "aiapigo/internal/app"

// resolveKeyCreatePerms 计算新建密钥的档位掩码与类型（含提权防护）
//
// 档位：**只由用户等级决定**（2026-12-04 改）。
//
// ## 为什么不再用 EffectiveUserTierMaskFor
//
// 那个函数是 `UserAllowedTierMask(level) | UserExtraTierMask(uid)`，
// 会把额度包的档位并进来。于是：
//
//	免费用户（level=0，allowed=1）买一个 tier_mask=15 的体验包
//	  → allowed 变成 15
//	  → 建密钥时可以勾全档位
//	  → 能用 Trae/WorkBuddy 高级渠道
//
// 需求方明确「Trae、WorkBuddy 这种就是高级档位的」——即高级渠道
// 只对付费用户开放。若额度包能给档位，9.9 元的体验包就能拿到
// 159 元重度月卡的渠道权限，价格梯度直接失效。
//
// 所以现在 allowed = UserAllowedTierMask(level)：免费=1（仅 bit0），
// 付费=15（全档位）。想用高级渠道只有一条路：买档位包把等级提到付费。
//
// ## 额度包还剩什么
//
// 只剩「量」：Token Plan 通道扣它的 token_used。不再影响权限。
// 这与 `auth_part2.go` 的 2026-12-04 口径一致（那边也不再并 ExtraTierMask）。
//
// ## 反代标记：必须显式读 body.key_type。
//
// 曾经这里完全不读 key_type，只按 mask 推导类型：
//
//	keyType := app.KeyTypeFromMask(mask)
//
// 前端勾「反代渠道」发的是 {"key_type":6} 且纯反代不带 key_tiers，
// 于是 mask=0 → 被下面 `if mask == 0 { mask = allowed }` 补成该等级的最大掩码
// → KeyTypeFromMask(15) = 5（全权限），key_type=6 被彻底丢掉。
//
// 后果是**提权**：用户点「反代渠道」得到一把 key_type=5 的全权限密钥。
// 而 SourceAllowedFor 对 key_type=5 是「反代源和普通源全放行」
// （见 internal/app/sources.go 的 relay 分支），比真正的反代密钥(6)权限更大
// ——6 走普通源时还受 tierMask 限制，5 连这层限制都绕过。
//
// 返回 (掩码, 密钥类型, 错误文案)。
func (s *Server) resolveKeyCreatePerms(uid, level int, body map[string]any) (int, int, string) {
	mask := appInt(body, "key_tiers")
	// 上限 = 等级上限 | 有效额度包开放的档位（2026-12-04 最终口径）。
	//
	// 用 EffectiveUserTierMaskFor 而不是 UserAllowedTierMask：
	// 高级量包（tier_mask=8）的语义就是「临时解锁高级渠道」，
	// 用户必须能把它勾进密钥，否则那个包白买。
	//
	// 包失效（用完/到期）后该函数自动回到纯等级掩码，
	// 已建好的密钥在运行时由 auth_part2.go 的 EffectiveTierMask 裁剪回落。
	allowed := s.App.EffectiveUserTierMaskFor(uid, level)

	isRelay := false
	if v, ok := body["key_type"]; ok && v != nil && appInt(body, "key_type") == app.KEYTypeRelay {
		isRelay = true
	}
	// 反代标记：**不再有等级门槛**（2026-11-27）。
	//
	// 需求：「反代渠道现在等于最高等级的……初级也可以调用，但是是走阶梯的，
	// 反正我们有倍率在那儿」。反代渠道既然等同最高档，能否使用它就应当由
	// **档位勾选 + 跨档倍率**决定，而不是再额外要求 level>=3：
	//
	//	勾了最高档（bit3）→ 可调反代渠道，按 ×1.24 计费
	//	没勾最高档        → 调不到反代渠道
	//
	// 因此这里删掉了原先的 `if isRelay && !UserRelayAllowed(uid) → 拒绝`。
	// 注意 key_type=6 仍保留为「纯反代密钥」的标记（不授权任何公共档位），
	// 它现在与「勾了最高的普通密钥」在访问反代渠道上等价。
	//
	// 安全边界不变：能不能**创建反代渠道源**（供给侧、要托管上游凭据）
	// 仍由 users.relay_enabled 逐用户开通（见 UserCanCreateRelaySource），
	// 那是完全不同的一件事，不受本次放开影响。
	if mask == 0 {
		// 纯反代密钥：掩码就该是 0（不授权任何公共档位），
		// 不能再补成 allowed，否则等于顺手送了一份档位权限。
		if !isRelay {
			mask = allowed
		}
	}
	// **2026-12-04 最终口径：允许勾选「有包支撑」的高档位。**
	//
	// ## 为什么不再一律裁到等级上限
	//
	// 上一版是 `mask &= UserAllowedTierMask(level)`，免费用户只能勾 bit0。
	// 但需求方要「让用户自己选加免费量还是加高级量」——高级量包
	// （tier_mask=8）的语义就是临时解锁高级渠道。若密钥连 bit3 都勾不上，
	// 那个包就白买了（运行时并集里有 bit3，但密钥没有，与运算后仍是 0）。
	//
	// 所以上限改为「等级上限 | 当前有效额度包开放的档位」，
	// 也就是 EffectiveUserTierMaskFor —— 回到 2026-11-27 的写法。
	//
	// ## 那「免费用户 9.9 元撬掉高级渠道」的顾虑怎么办
	//
	// 靠**商品定价**解决，不靠剥夺机制：
	//
	//	免费量包（tier_mask=0）  → 便宜，但勾不到高档位
	//	高级量包（tier_mask=8）  → 贵约 2.5 倍，能勾 bit3
	//
	// 用户看得见差价。这比「买包也用不了」的隐性限制好卖得多。
	//
	// ## 仍然裁剪而不是报错
	//
	// 对**存量密钥**安全（用户改密钥时不会被拒），语义是「你要的比你能拿的
	// 多，就拿你能拿的」。报错会让免费用户完全无法建密钥。
	mask &= allowed
	if mask&^15 != 0 {
		return 0, 0, "档位取值非法"
	}
	// 单档位收敛（2026-12-04）：一把密钥只属于一个档位，多档位取最高的一档。
	//
	// 放在 mask &= allowed 之后：先裁掉他买不起的档位，再收敛。
	// 反过来的话，「勾了最高但没包支撑」的用户会先收敛成最高档、
	// 再被裁成 0，得到一把调不到任何源的密钥。
	mask = app.SingleTierMask(mask)
	keyType := app.KeyTypeFromMask(mask)
	if isRelay {
		keyType = app.KEYTypeRelay
	}
	return mask, keyType, ""
}
