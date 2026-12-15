// 本文件由 relaycron.go 按职责拆分而来（原文件超 200 行硬上限）。
package app

// RelayAccountCredits 查询账号积分（对齐 PHP relay_account_credits）
//
// keyID 是 source_keys.id：可续期渠道（qoder）需要在查询前先把过期 token 换掉
// 并把新 token 回写到该行，否则每次查询都在用旧 token 撞 401。
func (a *App) RelayAccountCredits(protocol, plain string, keyID int) RelayCreditsResult {
	switch protocol {
	case "trae":
		// 走 Resolve：过期凭据先续期再查（2026-12-11）。用 Parse 会让过期账号
		// 永远查不到积分——即使 refreshToken 完全可用。
		cred := a.TraeResolveCredential(plain, keyID)
		if cred == nil {
			return RelayCreditsResult{Error: "Trae 凭据格式不对，请重新上传 storage.json"}
		}
		if msg := TraeCredentialError(cred); msg != "" {
			return RelayCreditsResult{Error: msg}
		}
		r := a.TraeFetchCredits(cred)
		if !r.OK {
			return RelayCreditsResult{Error: r.Error}
		}
		var remain float64
		if r.Remain != nil {
			remain = *r.Remain
		}
		// 额度包明细一并透传：Trae 上游本来就给 user_entitlement_pack_list，
		// 只回合计数字时界面看不出这些额度是哪几个包给的、哪个先到期
		// （解析见 trae_probe_packs.go）。
		return RelayCreditsResult{
			OK: true, Remain: remain, Packages: r.Packages, Message: r.Message,
		}
	case "workbuddy":
		cred := WorkBuddyParseCredential(plain)
		if cred == nil {
			return RelayCreditsResult{Error: "WorkBuddy 凭据格式不对"}
		}
		r := a.WorkBuddyFetchCredits(plain)
		if !r.OK {
			return RelayCreditsResult{Error: r.Error}
		}
		// WorkBuddy 的余额是「各套餐本周期剩余额之和」，套餐之间互不共享，
		// 所以总额 = 各套餐 CycleCapacitySize 之和（逐个 clamp 后再加，见
		// WorkBuddyFetchCredits 的注释）。把明细一并带出去：
		// 只回一个合计数字时，弹窗里「查积分」看不到是哪个套餐、各自还剩多少、
		// 什么时候到期——这正是「查积分不显示套餐」的成因。
		totalCap := 0.0
		for _, acc := range r.Accounts {
			if v, ok := acc["capacity"].(float64); ok && v > 0 && strOf(acc, "unit") == "credits" {
				totalCap += v
			}
		}
		res := RelayCreditsResult{
			OK: true, Remain: r.Total, Message: r.Message, Packages: r.Accounts,
			ResourcePoints: r.ResourceTotal,
		}
		if totalCap > 0 {
			res.Total = &totalCap
		}
		return res
	case "qoder":
		// 额度是「主额度 + 加油包」的合并账，见 qoder_account.go
		return a.QoderFetchCredits(plain, keyID)
	case "doubao":
		// 豆包有两套账：额度（/alice/commerce，网页上看到的数字）与积分（/commerce/benefit_supply）。
		// 额度才是用户关心的余额，作为主显示；积分常为 0，只作为补充。
		cred := DoubaoParseCredential(plain)
		if cred == nil {
			return RelayCreditsResult{Error: "豆包凭据不可用，请先填写 Cookie"}
		}
		q := a.DoubaoFetchQuota(cred)
		if !q.OK {
			return q
		}
		if c := a.DoubaoFetchCredits(cred); c.OK && c.Remain > 0 {
			q.Message += "；积分 " + doubaoCreditText(c.Remain)
		}
		return q
	}
	return RelayCreditsResult{Error: "该渠道暂不支持积分查询"}
}

// RelayAccountCheckin 执行一次每日签到（对齐 PHP relay_account_checkin）
//
// keyID 同 RelayAccountCredits：qoder 在领取前可能需要先续期 token。
func (a *App) RelayAccountCheckin(protocol, plain string, keyID int) RelayCheckinResult {
	switch protocol {
	case "trae":
		// 同上：过期即续期，否则签到会在本地被直接判死（2026-12-11）。
		cred := a.TraeResolveCredential(plain, keyID)
		if cred == nil {
			return RelayCheckinResult{State: "failed", Message: "Trae 凭据格式不对"}
		}
		if msg := TraeCredentialError(cred); msg != "" {
			return RelayCheckinResult{State: "failed", Message: msg}
		}
		// 透传 account_key：签到换号后要把新号写回该账号的设备覆盖档
		// （实现「一个账号一个设备号」，下次直接用能用的号）
		r := a.TraeCheckin(cred, RelayAccountKey(protocol, plain))
		if !r.OK {
			return RelayCheckinResult{State: "failed", Message: r.Message}
		}
		// TraeCheckin 内部已做过 PHP 映射，这里直接透传；再映射一遍会让
		// 已签到的账号被判成「签到失败」（历史 bug）。
		return RelayCheckinResult{State: r.Status, Message: r.Message}
	case "workbuddy":
		cred := WorkBuddyParseCredential(plain)
		if cred == nil {
			return RelayCheckinResult{State: "failed", Message: "WorkBuddy 凭据格式不对"}
		}
		r := a.WorkBuddyCheckin(plain)
		if !r.OK {
			return RelayCheckinResult{State: "failed", Message: r.Message}
		}
		return RelayCheckinResult{State: r.Status, Message: r.Message}
	case "qoder":
		// 每日活动「领取」是真发送 POST claim，语义与 trae/workbuddy 同类
		return a.QoderClaimCampaign(plain, keyID)
	case "doubao":
		// 豆包每日签到领 200 额度（scene=pc_incentive_task_mvp_v3）
		cred := DoubaoParseCredential(plain)
		if cred == nil {
			return RelayCheckinResult{State: "failed", Message: "豆包凭据不可用，请先填写 Cookie"}
		}
		return a.DoubaoCheckin(cred)
	}
	return RelayCheckinResult{State: "unsupported", Message: "该渠道暂不支持签到"}
}

// creditTask 一个积分刷新任务
type creditTask struct {
	sid                  int
	at                   int64
	keyID                int
	protocol, key, plain string
}

// checkinTask 一个签到任务
type checkinTask struct {
	sid                              int
	next                             int64
	keyID                            int
	protocol, key, plain, start, end string
}
