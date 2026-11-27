// 反代账号「什么时候能再用」的单一来源。
//
// 背景（2026-11-26 真实问题）：管理员的账号积分已经耗尽（credits_remain=0），
// 但后台徽标显示「可用」。根因是徽标只看 Redis 里的冷却键（qcd:/kcd:），
// 而积分耗尽是**上游按账号记账**的事实，不会自动在 Redis 留下冷却键——
// 除非恰好撞到一次 402 响应。于是「余额 0 但从未被拒过」的账号一路绿灯。
//
// 更严重的是：代码里写着「积分用完就跳过该账号」（skipNoCredit 字段与
// allNoCreditOrQuota 的文案），但这个计数**从未被赋值**，转发链路也
// 完全不读积分——文案承诺的跳过行为从未生效。
//
// 本文件把「该账号还要等多久才能用」收敛成一个函数，供两处共用：
//  1. 后台徽标（keyHealthOf）：显示「额度已用完 · 距恢复 3h20m」
//  2. 转发跳过（keySkippable）：积分 0 的账号本轮直接越过
//
// 恢复时刻的口径（与弹窗「高级选项」的设置一致，不另造一套）：
//   - 账号开了自动签到 → 下次签到时刻（过了这个点签一下就有额度了）
//   - 否则 → 源的「额度刷新整点」quota_reset_hour（默认 0 点）
//   - 两者都取不到 → 次日零点兜底（与 QuotaResetAt 的默认一致）
package app

import (
	"time"
)

// RelayCreditRecover 账号因「积分用完」需要等待多久才能恢复（秒）
//
// 返回 0 表示不需要等（积分未知、或仍有余额）。
//
// 参数：
//   - src  源行（要读 quota_reset_hour）
//   - st   该账号的状态行（要读积分余额与签到计划）
//   - now  当前时间（测试可注入）
func (a *App) RelayCreditRecover(src map[string]any, st RelayState, now time.Time) int {
	// 积分未知（从未查到过 / 查询失败保留旧值）：不判定。
	// 这一条很关键——把「不知道」当成「用完」会让所有还没查过积分的
	// 账号被无谓跳过，等于把新加的渠道全部锁死。
	if st.CreditsRemain == nil {
		return 0
	}
	if *st.CreditsRemain > 0 {
		return 0
	}

	// 统一到站内时区再算：QuotaResetAtFrom 内部用 time.Date 构造当天整点，
	// 若 now 还挂在 UTC 上，年月日与时刻会各按各的时区取，跨零点附近
	// 会整整差一天。归一是幂等操作，调用方传本地时间也不受影响。
	if a.loc != nil {
		now = now.In(a.loc)
	}
	target := a.relayCreditRecoverAt(src, st, now)
	sec := int(target.Sub(now).Seconds())
	if sec < 1 {
		// 已过恢复点却仍是 0：说明签到/刷新没成功（或刷新时刻已过）。
		// 给 60 秒而不是 0：0 会被上层当作「已恢复」，导致每轮都重试
		// 一个注定失败的账号，把上游打出一串 402。
		return 60
	}
	if sec > 86400 {
		sec = 86400
	}
	return sec
}

// relayCreditRecoverAt 计算恢复时刻（RelayCreditRecover 的时间点版本）
//
// 优先用「下次签到时刻」：这是积分回来的真实途径（签到给额度）。
// 签到未开启时退回「额度刷新整点」——部分渠道（魔塔社区）是每日额度，
// 到点自动重置，不需要签到。
//
// 签到时刻**已过**时不再退回刷新整点（2026-11-26 修）：
// 那种情况说明这次签到没跑成（或还没轮到），退到次日 0 点会给出
// 一个 9 小时级别的倒计时，把「其实马上就该重试签到」误报成「等一天」。
// 返回 now 让调用方走「兜底 60 秒」分支，让调度器尽快再试一次。
func (a *App) relayCreditRecoverAt(src map[string]any, st RelayState, now time.Time) time.Time {
	if st.CheckinEnabled == 1 && st.NextCheckinAt != nil && *st.NextCheckinAt > 0 {
		t := time.Unix(*st.NextCheckinAt, 0).In(a.Loc())
		if t.After(now) {
			return t
		}
		// 签到时刻已过：交回调用方按「即将恢复」处理，不编造更远的时刻。
		return now
	}
	return a.QuotaResetAtFrom(src, now)
}

// relayStateOf 取某个密钥行对应的账号状态（非反代源 / 无账号标识时 ok=false）
//
// 为什么要从密钥行反查：转发链路手上只有 source_keys 的一行（含加密凭据），
// 而积分状态按 (source_id, account_key) 存。account_key 是凭据派生标识，
// 必须解密后现算——这也是这里唯一一次解密，只在「反代源 + 要判积分」时发生。
func (a *App) relayStateOf(src, sk map[string]any) (RelayState, bool) {
	if src == nil || sk == nil {
		return RelayState{}, false
	}
	protocol := strOf(src, "protocol")
	if !RelayProtocols()[protocol] {
		return RelayState{}, false
	}
	plain := a.KeyDecrypt(strOf(sk, "key_value"))
	if plain == "" {
		return RelayState{}, false
	}
	accKey := RelayAccountKey(protocol, plain)
	if accKey == "" {
		return RelayState{}, false
	}
	st := a.RelayStateGet(intOf(src, "id"), accKey)
	return st, true
}
