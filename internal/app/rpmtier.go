// 限速档位的取值：用户等级 vs 付费额度包（2026-12-03 计费体系改造）。
//
// 从 rpm.go 拆出：rpm.go 已 184 行，塞进这段判定会破 200 行目标线。
// 拆分依据是职责——rpm.go 管「怎么计数、怎么拒绝」，本文件只回答
// 「这次请求该用哪一档的限速」。
//
// ## 口径（需求方 2026-12-03 明确，推翻 2026-11-30 的旧口径）
//
//	生效档位 = max(用户等级, 所有 kind=paid 且有效的额度包里的最高档位)
//
// 旧口径是「额度包不改变限速档位，否则买一个包就能绕过限速」。
// 本次需求明确区分赠送与付费：
//
//	赠送包 → 能调高档模型，但限速**仍按用户原等级**（防白嫖刷量，旧顾虑仍成立）
//	付费包 → 限速**按包内档位**（用户付了钱，就该爽用；再限速等于卖了个假货）
//
// 所以防绕过没有取消，只是收窄到「赠送包」这一侧：管理员给谁发赠送包
// 都不会顺带送他一个高限速档，这正是旧注释要保护的东西。
//
// ## 失效自动回落
//
// 不另写一套「包是否有效」的判断，直接复用 usergrant.GrantSet.Active()：
// 停用 / 过期 / 用尽任一成立，包就从 Active() 里消失 → 这里返回 -1
// → 生效档位退回用户等级。库里数据不动，额度恢复后自动再次生效。
package app

// UserPaidGrantMaxTier 该用户当前有效**付费**额度包能顶到的最高档位
//
// 返回 -1 表示「没有任何有效付费包」（不是 0：0 是「初级档」这个真实档位）。
// 只看 kind=paid，赠送包一律不参与（见文件头）。
//
// 为什么单独一个方法而不是塞进 RPMLimitFor：调用点不止限速一处
// （限速提示文案、后台展示「你的限速按哪档走」都要用），
// 且它依赖 DB/Redis 缓存，与纯决策的 RPMLimitFor 混在一起会让单测难做。
func (a *App) UserPaidGrantMaxTier(userID int) int {
	if userID <= 0 {
		return -1
	}
	// GetSet 出错时返回空集合（方向是「少放行」），这里自然得到 -1 = 不提升
	return a.UserGrantSet(userID).PaidMaxTier(a.Now())
}

// EffectiveRPMLevel 本次请求实际生效的限速档位
//
//	生效档位 = max(用户等级, 有效付费包的最高档位)
//
// 取 max 而不是「有包就用包的档位」：用户等级本来就高于包内档位时
// （最高等级用户买了个高级档的包），不能反而被降速。
func (a *App) EffectiveRPMLevel(c *Client) int {
	if c == nil {
		return 0
	}
	level := 0
	if c.User != nil {
		level = intOf(c.User, "level")
	}
	// 超级密钥（未绑定用户）没有额度概念，直接按原样返回等级，
	// 不查库也不提升——RPMLimitFor 会把它单独判成不限（-1）。
	if c.UserID == nil || *c.UserID <= 0 {
		return level
	}
	if t := a.UserPaidGrantMaxTier(*c.UserID); t > level {
		level = t
	}
	return level
}
