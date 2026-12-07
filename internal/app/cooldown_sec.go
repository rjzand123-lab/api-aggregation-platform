// 冷却时长的可配置口径（2026-11-27 需求）。
//
// 背景：此前三档冷却时长全是硬编码常量——密钥限流恒 60 秒、额度耗尽恒锁到
// 刷新整点、积分用完恒 60 秒。管理员无法按自己渠道的脾气调整：
// 有的上游限流窗口就是一天，60 秒等于没冷却；有的账号零点刷新后额度充足，
// 锁 24 小时纯属浪费容量。
//
// 本文件把「跳过多久」收敛成三个可配置项，每个都支持
// **源级单独设置覆盖全局**（与 session_affinity / key_exclusive 同一套三态思路）：
//
//	0  → 跟随全局默认
//	>0 → 该源单独指定秒数
//
// 三档语义（按跳过原因区分，互不影响）：
//
//	key_cooldown_sec    密钥撞限流（本分钟内不许再打该密钥），全局默认 60 秒
//	quota_cooldown_sec  账号今日额度耗尽，全局默认 24 小时（0 点刷新场景可用「到刷新整点」）
//	credit_cooldown_sec 反代账号积分用完，全局默认 24 小时；**签到已排定的账号
//	                    仍按签到时刻恢复**（见 RelayCreditRecover），签到才是
//	                    积分回来的真实途径，锁满 24 小时会把签到的意义抵消掉。
//
// 为什么用「秒」而不是「小时」：三档粒度差异大（60 秒 vs 86400 秒），
// 统一到秒避免出现「0.5 小时」这种没法表达的值；界面上给小时换算提示即可。
package app

// 冷却时长的设置键与默认值
const (
	SettingKeyCooldownSec    = "key_cooldown_sec"    // 密钥限流冷却
	SettingQuotaCooldownSec  = "quota_cooldown_sec"  // 额度耗尽冷却
	SettingCreditCooldownSec = "credit_cooldown_sec" // 反代积分用完冷却

	// DefaultKeyCooldownSec 密钥限流默认 60 秒
	//
	// 上游（魔塔社区等）的限流窗口就是「这一分钟内不许再打」。
	// 按「到下一个整分钟」算会在 12:00:59 只冷却 1 秒，等于没冷却，
	// 所以默认固定 60 秒。
	DefaultKeyCooldownSec = 60

	// DefaultQuotaCooldownSec 额度耗尽默认 24 小时
	DefaultQuotaCooldownSec = 86400

	// DefaultCreditCooldownSec 积分用完默认 24 小时
	DefaultCreditCooldownSec = 86400

	// cooldownSecMax 上限 7 天：配置手误（如把秒当成小时填）时不至于锁死账号
	cooldownSecMax = 7 * 86400
)

// cooldownSecResolve 解析一档冷却时长：源级覆盖 > 全局设置 > 代码默认
//
// 返回 0 表示「不该有固定时长」（调用方自行决定，如按刷新整点/签到时刻算）。
// 只有明确配置成负数才视为「关闭固定时长」，配置 0 与缺省一律按默认值处理——
// 0 是最容易被「清空输入框」写进库的值，把它当成「立即恢复」会让冷却形同虚设。
func (a *App) cooldownSecResolve(src map[string]any, column, settingKey string, def int) int {
	// 源级覆盖优先（>0 才生效）
	if src != nil && column != "" {
		if v, ok := src[column]; ok && v != nil {
			if n := intOf(src, column); n > 0 {
				return clampCooldownSec(n)
			}
		}
	}
	// 全局设置
	if settingKey != "" {
		if n := atoiSafe(a.SettingGet(settingKey, "")); n > 0 {
			return clampCooldownSec(n)
		}
	}
	return clampCooldownSec(def)
}

// clampCooldownSec 把冷却秒数夹到合法区间
func clampCooldownSec(sec int) int {
	if sec < 1 {
		return 1
	}
	if sec > cooldownSecMax {
		return cooldownSecMax
	}
	return sec
}

// KeyCooldownSec 密钥撞限流的冷却秒数（源级可覆盖，默认 60）
func (a *App) KeyCooldownSec(src map[string]any) int {
	return a.cooldownSecResolve(src, "key_cooldown_sec", SettingKeyCooldownSec, DefaultKeyCooldownSec)
}

// QuotaCooldownSec 账号额度耗尽的冷却秒数（源级可覆盖，默认 24 小时）
//
// 注意这是「固定时长」口径。仍想要「锁到下次刷新整点」的渠道，
// 把该源此列配成 quota_cooldown_follow_reset=1 即可（见 QuotaCooldownUsesReset）。
func (a *App) QuotaCooldownSec(src map[string]any) int {
	return a.cooldownSecResolve(src, "quota_cooldown_sec", SettingQuotaCooldownSec, DefaultQuotaCooldownSec)
}

// QuotaCooldownUsesReset 额度冷却是否改为「锁到刷新整点」而非固定时长
//
// 部分渠道（魔塔社区）是每日额度、到点自动重置，锁到整点比锁 24 小时更准。
// 默认 0 = 用固定时长（符合本次需求「默认就是 24 小时」）。
func (a *App) QuotaCooldownUsesReset(src map[string]any) bool {
	if src != nil {
		if v, ok := src["quota_cooldown_follow_reset"]; ok && v != nil {
			return intOf(src, "quota_cooldown_follow_reset") == 1
		}
	}
	return a.SettingGet("quota_cooldown_follow_reset", "0") == "1"
}

// CreditCooldownSec 反代账号积分用完的冷却秒数（源级可覆盖，默认 24 小时）
func (a *App) CreditCooldownSec(src map[string]any) int {
	return a.cooldownSecResolve(src, "credit_cooldown_sec", SettingCreditCooldownSec, DefaultCreditCooldownSec)
}

// cooldownWaitText 把冷却秒数转成人类可读文案（用于跳过原因展示）
//
// 取整规则：不足 1 分钟按秒、不足 1 小时按分钟、否则按小时。
// 不追求精确到秒——这段文案只用于让管理员一眼看出「是几秒还是几小时」，
// 精确倒计时由后台徽标按 Redis TTL 实时算。
func cooldownWaitText(sec int) string {
	if sec < 60 {
		return Itoa(sec) + " 秒"
	}
	if sec < 3600 {
		return Itoa(sec/60) + " 分钟"
	}
	h := sec / 3600
	if h >= 24 {
		return Itoa(h/24) + " 天"
	}
	return Itoa(h) + " 小时"
}

// clampCooldownInput 规范化「入参」的冷却秒数
//
// 与 clampCooldownSec 的区别：这里 0 是合法值（表示「跟随全局默认」），
// 不能夹成 1。只有负数（表单误传）按 0 处理，超上限按上限夹。
func clampCooldownInput(sec int) int {
	if sec <= 0 {
		return 0
	}
	if sec > cooldownSecMax {
		return cooldownSecMax
	}
	return sec
}
