// 贡献者密钥归属：判定「本次实际用的上游密钥是否属于当前用户」（2026-11-27）。
//
// 这是「贡献者调用自己的账号不扣额度包、只收平台服务费」的实现基础。
//
// 为什么必须看**实际使用的上游密钥**而不是请求的模型或源：
// 一个源下可能挂多把密钥（管理员的主账号 + 用户贡献的账号），
// 同一次请求可能打到任意一把。只有看 source_keys.id 才知道这次
// 究竟用了谁的账号——这与 UsedExtraTier 看实际源、不看模型名同一思路。
package app

// IsOwnContributedKey 本次请求是否使用了「当前用户自己贡献的上游密钥」
//
// 返回 true 表示应走「平台服务费」计费：不扣额度包 token，只收 ×0.1。
//
// 参数：
//
//	userID      调用者 users.id
//	sourceKeyID 本次实际使用的 source_keys.id（0 = 未知/未落定）
//
// 任一为 0 一律返回 false：无法确认归属时按正常计费走。
// 这个方向是刻意的——免费调用是「优惠」，拿不准时不该给优惠。
func (a *App) IsOwnContributedKey(userID, sourceKeyID int) bool {
	if userID <= 0 || sourceKeyID <= 0 {
		return false
	}
	row, err := a.DB.QueryRow(
		"SELECT owner_user_id, status FROM source_key_owners WHERE source_key_id = ? LIMIT 1",
		sourceKeyID)
	if err != nil || row == nil {
		return false
	}
	// 只有生效中的归属才算：已解除（上游失效/积分耗尽）的不再免费
	if intOf(row, "status") != 1 {
		return false
	}
	return intOf(row, "owner_user_id") == userID
}

// KeyOwnerOf 查某把上游密钥的归属用户（0 = 无归属）
//
// 供选源阶段的「贡献者优先」排序使用：贡献者请求时应优先选中
// 自己贡献的密钥，否则「贡献了却轮不到自己用」——权益形同虚设。
func (a *App) KeyOwnerOf(sourceKeyID int) int {
	if sourceKeyID <= 0 {
		return 0
	}
	row, err := a.DB.QueryRow(
		"SELECT owner_user_id FROM source_key_owners WHERE source_key_id = ? AND status = 1 LIMIT 1",
		sourceKeyID)
	if err != nil || row == nil {
		return 0
	}
	return intOf(row, "owner_user_id")
}

// OwnContributedKeyIDs 某用户贡献的、当前生效的全部上游密钥 id
//
// 供选源阶段一次性取出（避免逐把查库）。返回集合用于 O(1) 判定。
//
// 空集合 = 该用户没有贡献任何生效密钥（最常见的情况，不产生额外开销）。
func (a *App) OwnContributedKeyIDs(userID int) map[int]bool {
	out := map[int]bool{}
	if userID <= 0 {
		return out
	}
	rows, err := a.DB.Query(
		"SELECT source_key_id FROM source_key_owners WHERE owner_user_id = ? AND status = 1", userID)
	if err != nil {
		return out
	}
	for _, r := range rows {
		if id := intOf(r, "source_key_id"); id > 0 {
			out[id] = true
		}
	}
	return out
}

// RevokeKeyOwner 解除一把密钥的贡献归属（上游失效/积分耗尽时调用）
//
// 需求：「他这个什么时候消失呢？就是他上游没了的时候。他那个账号
// 假如说是花钱的那一种，他的账号没额度了，那就取消他使用高级这边」
//
// 只置 status=0 并记录原因，**不删行**：保留历史便于对账与申诉，
// 且「同一把密钥被重新贡献」时可以直接复用这一行（见 UpsertKeyOwner）。
func (a *App) RevokeKeyOwner(sourceKeyID int, reason string) error {
	if sourceKeyID <= 0 {
		return nil
	}
	_, _, err := a.DB.Exec(
		"UPDATE source_key_owners SET status = 0, revoked_at = NOW(), revoke_reason = ? WHERE source_key_id = ? AND status = 1",
		reason, sourceKeyID)
	return err
}

// UpsertKeyOwner 建立/恢复一把密钥的贡献归属
//
// 用 ON DUPLICATE KEY UPDATE 而不是「先查再插」：并发下两次提交
// （用户重复点击）会同时通过「查不到」然后都去插，产生唯一键冲突错误。
// 依赖 uk_source_key 唯一索引做幂等。
func (a *App) UpsertKeyOwner(sourceID, sourceKeyID, ownerUserID, rewardPlan int) error {
	if sourceID <= 0 || sourceKeyID <= 0 || ownerUserID <= 0 {
		return nil
	}
	_, _, err := a.DB.Exec(
		`INSERT INTO source_key_owners (source_id, source_key_id, owner_user_id, reward_plan, status)
		 VALUES (?, ?, ?, ?, 1)
		 ON DUPLICATE KEY UPDATE
		   owner_user_id = VALUES(owner_user_id),
		   reward_plan = VALUES(reward_plan),
		   status = 1,
		   revoked_at = NULL,
		   revoke_reason = ''`,
		sourceID, sourceKeyID, ownerUserID, rewardPlan)
	return err
}

// SourceRating 读某源评级（未评级按 C）
func (a *App) SourceRating(sourceID int) string {
	if sourceID <= 0 {
		return RatingC
	}
	row, err := a.DB.QueryRow("SELECT rating FROM source_rating WHERE source_id = ? LIMIT 1", sourceID)
	if err != nil || row == nil {
		return RatingC
	}
	return NormalizeRating(strOf(row, "rating"))
}

// SetSourceRating 设置某源评级（管理端调用）
//
// 用 ON DUPLICATE KEY UPDATE 保证幂等：source_rating 以 source_id 为主键。
func (a *App) SetSourceRating(sourceID int, rating, note, operator string) error {
	if sourceID <= 0 {
		return nil
	}
	r := NormalizeRating(rating)
	_, _, err := a.DB.Exec(
		`INSERT INTO source_rating (source_id, rating, note, updated_by)
		 VALUES (?, ?, ?, ?)
		 ON DUPLICATE KEY UPDATE rating = VALUES(rating), note = VALUES(note), updated_by = VALUES(updated_by)`,
		sourceID, r, note, operator)
	return err
}

// GrantTokensForRating 按评级算贡献礼包 token 额度
//
// 需求：「取决于他贡献的上游那一种，就是限流频率」——
// 评级越高（限流越松、速度越快）给得越多。
//
// base 是基准档（C 级）的 token 数，由调用方传入（来自 settings 配置）。
// 这样数值可运营调整，不必改代码。
func GrantTokensForRating(base int64, rating string) int64 {
	if base <= 0 {
		return 0
	}
	f := RatingGrantFactor(rating)
	return int64(float64(base) * f)
}

// ListSourceRatings 列出全部启用源及其评级（未评级的按 C 展示）
//
// 管理端评级页用：管理员需要在一个列表里看到「所有源当前是什么级别」，
// 未评级的也要出现（否则新加的源永远评不到）。
//
// 2026-11-27 补查 base_url：评级表前端一直有「上游地址」列，但这里从来没
// 查过该字段，那一列永远空白——管理员评定评级时最需要的恰恰是「这是哪个
// 上游」，只能靠源名猜。属于「前端有列、后端没给值」的静默契约缺口。
func (a *App) ListSourceRatings() []map[string]any {
	rows, err := a.DB.Query(
		`SELECT s.id, s.name, s.base_url, s.tier, s.protocol,
		        COALESCE(r.rating, '') AS rating,
		        COALESCE(r.note, '') AS note
		 FROM api_sources s
		 LEFT JOIN source_rating r ON r.source_id = s.id
		 WHERE s.status = 1
		 ORDER BY s.priority ASC, s.id ASC`)
	if err != nil {
		return nil
	}
	out := make([]map[string]any, 0, len(rows))
	for _, r := range rows {
		rating := strOf(r, "rating")
		rated := rating != ""
		out = append(out, map[string]any{
			"source_id":    intOf(r, "id"),
			"name":         strOf(r, "name"),
			"base_url":     strOf(r, "base_url"),
			"tier":         intOf(r, "tier"),
			"tier_name":    TierName(intOf(r, "tier")),
			"protocol":     strOf(r, "protocol"),
			"rating":       NormalizeRating(rating),
			"rated":        rated, // 未评级 = false，前端可据此提示「待评级」
			"note":         strOf(r, "note"),
			"grant_factor": RatingGrantFactor(rating),
		})
	}
	return out
}
