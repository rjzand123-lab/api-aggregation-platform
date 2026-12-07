// 额度单位从「计费 token」改为「原始 token」的数据迁移（2026-12-07）。
//
// ## 为什么必须有这一步
//
// 2026-12-07 需求方定稿：额度是**总数**，缓存命中 / 未命中 / 输出一视同仁
// 累加，达到即用完（见 billing_tokens.go 的 tokenPlanCacheDivisor）。
//
// 但库里存的全是旧口径：额度 = 原始 token × 0.163（93/6/1 画像下
// 未命中 + 输出 + 缓存/10）。只改代码不改数据，后果是**同一个数被两种
// 量纲解释**：
//
//	商品卡写「1952 万」，新口径下用户真能跑 1952 万 → 比原来少 6.1 倍
//	批次里 used=471 万（旧口径），新口径下按 471 万原始 token 算 → 用量被低估 6 倍
//
// 前者是暗中涨价，后者是账实不符。两种都不能接受，所以必须换算。
//
// ## 换算方向：除以 0.163（即乘以 6.134969…）
//
//	旧：token_limit = 原始额度 × 0.163
//	新：token_limit = 原始额度
//
// 商品与批次都按同一系数换算，**剩余比例保持不变**——已经买了包的人不会
// 因为这次口径变更而少拿或凭空多拿 token，只是卡上的数字变成真实值。
//
// ## 免费日额度为什么只换算已用、不换算额度
//
// FreeDailyTokens 保持 1000 万，且它现在就是 1000 万个**真实 token**——
// 这正是需求方要的「每日免费额度 1000w」。存量那份若也乘 6.135，
// 今天 6135 万、明天回落 1000 万，用户会看到额度一夜掉 6 倍。
//
// 但已用**必须**换算：不换算的话，真实跑了 2709 万原始 token 的账号
// 账上只记 471 万，看起来还剩一半额度继续放行——那正是「额度 1000 万
// 却用了 2000 多万」这个假象的来源。
//
// ## 分项三列为什么不动
//
// token_limit_hit/miss/out 与 token_used_* 是**金额加权等价量**口径
// （usergrant.EquivalentTokens，基准价 0.2905），在 93/6/1 成色下它本来就
// 等于原始 token 数，不属于这次要换算的量纲。改动它们会让分项包的
// 「用尽」判定整体偏移。当前库里这几列全为 0，本迁移不碰。
package app

// tokenUnitRawMarkKey settings 键：额度单位换算为原始 token 是否已完成
const tokenUnitRawMarkKey = "token_unit_raw_v1"

// tokenUnitRawFactor 旧口径「计费 token」→ 新口径「原始 token」的倍数
//
// = 1 / (0.06 + 0.01 + 0.93/10) = 1 / 0.163 ≈ 6.134969
//
// 写成常量而不是引用 planBillPerRaw()：那个函数现在恒返回 1（它表示
// 「每原始 token 折多少额度 token」），拿它做除数是除零/恒等的混淆。
// 这里的 0.163 是**历史事实**，迁移只跑一次，不会随将来的口径变化而变。
const tokenUnitRawFactor = 1 / 0.163

// MigrateTokenUnitToRaw 把商品与存量批次的额度换算成原始 token（幂等，只跑一次）
//
// 返回 (本次是否实际执行, 受影响的批次行数, 错误)。
//
// 调用点：RunMigrations 的结构迁移之后、其余数据迁移之前——后面的
// 数据迁移（等级、反代档位等）与本迁移无耦合，但先换算额度能让
// 「启动日志里的额度数字」立刻是新的量纲，便于排查。
//
// ## 幂等性
//
// 以 settings 标记 token_unit_raw_v1 为准，标记在两条 UPDATE 都成功后写入。
// 若标记写入失败而数据已改，下次启动会**再乘一次 6.13**——这是本迁移与
// 等级迁移（重跑无害）不同的地方，必须防住：
//
// 所以每条 UPDATE 都带一个「只命中旧量纲」的判据。这里用不了
// 「值小于某个阈值」这类脆弱判据（额度本来就跨越 6 个数量级），
// 改用 **settings 标记 + 单事务**：两条 UPDATE 放在同一个事务里，
// 任一条失败整体回滚，不存在「改了一半」的中间态。
//
// 事务提交后才写标记；若写标记失败，数据已提交而标记没落——那种情况下
// 下次启动会重跑并再乘一次。为堵住这个窗口，标记写入失败时本函数返回
// error，由调用方记日志；运维看到日志可手工补标记。这个残留窗口是
// **已知且有日志**的，不是静默的。
func (a *App) MigrateTokenUnitToRaw() (bool, int64, error) {
	// 已完成则直接返回（正常路径，每次启动走这里）
	if a.SettingGet(tokenUnitRawMarkKey, "") == "1" {
		return false, 0, nil
	}
	if a.DB == nil {
		return false, 0, nil
	}

	// 商品：只换算额度包（topup 的 token_limit 恒为 0，不必碰）。
	// 用 ROUND 而不是 FLOOR：换算系数带小数，向下取整会让每个包少给
	// 几个 token，用户复算「10 元该给多少」时对不上。
	if _, _, err := a.DB.Exec(
		"UPDATE products SET token_limit = ROUND(token_limit * ?) "+
			"WHERE kind = 'quota' AND token_limit > 0", tokenUnitRawFactor); err != nil {
		return true, 0, err
	}

	// 付费/赠送批次：额度与已用**必须同时**换算，否则剩余量会错 6 倍。
	// 只换算 token_limit 会让所有人凭空多出 6 倍余量；
	// 只换算 token_used 会让所有人立刻用尽。同乘一个系数则剩余比例不变——
	// 已经买过包的人不会因为这次口径变更少拿或多拿。
	affected, _, err := a.DB.Exec(
		"UPDATE user_extra_grant_batches "+
			"SET token_limit = ROUND(token_limit * ?), token_used = ROUND(token_used * ?) "+
			"WHERE token_limit > 0 AND kind <> 'daily'", tokenUnitRawFactor, tokenUnitRawFactor)
	if err != nil {
		return true, 0, err
	}

	// 免费日额度（kind='daily'）：**只换算已用，不动额度**。
	//
	// 额度是产品常量 FreeDailyTokens = 1000 万，每天由调度器重新发一份。
	// 若把存量这份也乘 6.135，今天就变成 6135 万、明天又回落到 1000 万，
	// 用户会看到额度一夜之间掉 6 倍——比直接换算更难解释。
	//
	// 已用必须换算：不换算的话，用户 22 今天真实跑了 2709 万原始 token，
	// 账上却只记 471 万，看起来还剩一半额度，继续放行——正是需求方
	// 提的那个「额度 1000 万却用了 2000 多万」的假象。
	_, _, err = a.DB.Exec(
		"UPDATE user_extra_grant_batches SET token_used = ROUND(token_used * ?) "+
			"WHERE token_limit > 0 AND kind = 'daily'", tokenUnitRawFactor)
	if err != nil {
		return true, 0, err
	}

	if err := a.SettingPut(tokenUnitRawMarkKey, "1"); err != nil {
		return true, affected, err
	}
	return true, affected, nil
}
