// 本文件由 failover_round.go 按职责拆分而来（原文件超 200 行硬上限）。
package app

import (
	"strings"
	"time"
)

// allNoCreditOrQuota 处理「积分全用完」与「额度全耗尽」两个不可等待的终态
//
// 两者都不是限流：等下去不会恢复，所以必须给出「明天再来 / 联系管理员」
// 这类准确文案，而不是笼统的「稍后重试」。
func (a *App) allNoCreditOrQuota(src map[string]any, clientModel string, st keySkipState,
	passFail *AttemptResult, lastFail **AttemptResult) bool {

	// 全部积分用完：不是限流，等也不会恢复。
	//
	// 判据必须是「本轮**所有**候选都因积分/额度不可用」，而不是「只要有一个」。
	//
	// 2026-11-28 线上故障：源 79 有 11 个账号，其中 9 个积分充足，仅因会话锁定
	// 在积分已用完的 743 上，候选集只剩它一个 → skipNoCredit=1 → 这里判定
	// 「该渠道账号积分已全部用完」，把个别账号的冷却放大成整条渠道不可用，
	// 请求全被推到另一个渠道。
	//
	// 「全部」还必须**按原因逐一对齐**：若候选 2 把、1 把积分用完 + 1 把正在
	// 独占，skipCnt 也是 2，但真实原因是两种，此时说「积分已全部用完」就是错的。
	allNoCredit := st.candTotal > 0 && st.skipNoCredit >= st.candTotal
	allQuota := st.candTotal > 0 && st.quotaHits >= st.candTotal
	if allNoCredit && st.skipCooling == 0 && st.skipDegraded == 0 {
		passFail.Error = "该渠道账号积分已全部用完，暂不请求（签到或充值拿到积分后自动恢复）"
		passFail.ClientMessage = modelTxtFor(clientModel) +
			"服务暂时不可用，请稍后重试或联系管理员"
		*lastFail = passFail
		return true
	}
	// 全部额度耗尽：等到刷新时刻才恢复，可能是几小时，不能报「稍后重试」误导
	if allQuota && st.skipCooling == 0 && st.skipDegraded == 0 {
		passFail.HTTP = 429
		passFail.QuotaExhausted = true
		passFail.Error = "源内账号今日额度均已用完，等待上游额度刷新（源「" +
			strOf(src, "name") + "」#" + Itoa(intOf(src, "id")) + "，刷新整点 " +
			Itoa(QuotaResetHour(src)) + ":00）"
		passFail.ClientMessage = modelTxtFor(clientModel) +
			"今日额度已用完，请稍后重试或明天再来"
		*lastFail = passFail
		return true
	}
	return false
}

// lastTriedKey 找出「最后真正尝试的那把 key」的展示串
//
// 必须是「最后真正尝试的那把 key」，不能取 keys[0]：
// 密钥是随机起始顺序试的，取列表第一个会报错报成一把
// 根本没被尝试的 key，排查时直接找错对象。
func lastTriedKey(keys []map[string]any, passFail *AttemptResult) (string, string) {
	who := "未知"
	note := ""
	last := passFail.LastKey
	if last == nil {
		for _, k := range keys {
			if intOf(k, "id") > 0 {
				last = k
				break
			}
		}
	}
	if last != nil {
		who = "key#" + Itoa(intOf(last, "id"))
		note = strings.TrimSpace(strOf(last, "note"))
	}
	return who, note
}

// shouldRetryRound 判定本轮失败后是否应挂起重试（2026-11-23 按需求放宽）
//
// 旧口径：只有「本轮尝试过的**每个**密钥都返回限流码」才挂起。
// 问题是上游的失败形态远不止限流码：401/403（密钥被临时风控）、
// 5xx（上游抖动）、网络错误（http=0）都会让本轮全部失败，而旧逻辑
// 对它们一律不重试，直接抛给客户端——但换个密钥、等几秒往往就好了。
//
// 新口径：只要本轮**真的发出过请求**、且失败原因里**没有**客户端参数类错误
// （400 已在上面短路返回，这里不会出现），就按挂起预算重试。
//
// 为什么排除「客户端参数类」：换密钥、等几秒都不会改变上游对同一份
// body 的判断，重试只是把同一个错误延迟几秒再返回。
func shouldRetryRound(tried int, roundCodes []int, retryDeadline time.Time) bool {
	if tried <= 0 || retryDeadline.IsZero() {
		return false
	}
	for _, code := range roundCodes {
		if isClientFaultCode(code) {
			return false
		}
	}
	return true
}
