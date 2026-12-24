// 用户自建渠道（api_sources.user_id 非空）的平台调度与结算设置。
//
// 默认关闭：用户自建渠道只供本人使用；管理员打开后平台调度才纳入用户渠道，
// 并按比例给账号主结算收益（默认 0 = 不给）。
package app

const (
	// SettingUseUserSources 平台调度是否使用用户添加的账号（"1" 开启，默认 "0"）
	SettingUseUserSources = "use_user_sources"
	// SettingUserSourcePayoutPercent 平台使用他人用户渠道时给账号主的收益比例（%，默认 0）
	SettingUserSourcePayoutPercent = "user_source_payout_percent"
)

// UseUserSourcesEnabled 平台调度是否使用用户添加的账号（默认关闭）
func (a *App) UseUserSourcesEnabled() bool {
	return a.SettingGet(SettingUseUserSources, "0") == "1"
}

// UserSourcePayoutPercent 平台使用用户渠道时给账号主的收益比例（%，0 = 不给）
func (a *App) UserSourcePayoutPercent() int {
	n := a.SettingInt(SettingUserSourcePayoutPercent, 0)
	if n < 0 {
		return 0
	}
	if n > 100 {
		return 100
	}
	return n
}

// SourceOwnerID 源的归属用户 id（全局源 / 未知源返回 0）
func SourceOwnerID(src map[string]any) int {
	if src == nil {
		return 0
	}
	if id := IntPtrOf(src, "user_id"); id != nil && *id > 0 {
		return *id
	}
	return 0
}

// payoutUserSourceOwner 平台请求用了他人自建渠道时，按设置比例给账号主结算收益
func (a *App) payoutUserSourceOwner(ownerID, callerID, sourceID int, model string, cost float64, requestLogID int64) {
	if ownerID <= 0 || ownerID == callerID {
		return
	}
	pct := a.UserSourcePayoutPercent()
	if pct <= 0 {
		return
	}
	reward := roundTo(cost*float64(pct)/100, 6)
	if reward <= 0 {
		return
	}
	_ = a.billingApply(ownerID, reward, "user_source_reward", "用户渠道收益：模型 "+model, "system", billingMeta{
		Model:        model,
		SourceID:     sourceID,
		RequestLogID: requestLogID,
	}, false)
}
