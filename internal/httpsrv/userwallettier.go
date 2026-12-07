// 钱包页用的用户等级读取（消费去向展示需要「用户等级」判断是否跨档）。
//
// 为什么单独成文件：userwallet.go 已经承担 route=wallet 的组装职责，
// 再塞一个带 SQL 的取值函数会越过「一个文件一个职责」的边界。
//
// 关联：internal/app/billingspendtiers.go（消费去向聚合）、
// internal/httpsrv/userwallet.go（响应组装调用点）。
package httpsrv

import (
	"strconv"

	"aiapigo/internal/app"
)

// walletSpendTiers 组装「消费去向」区块的数据
//
// 只取今日 + 本月两段：累计口径对用户判断「最近为什么变贵了」没有帮助，
// 且累计跨度大时历史费率变更会让倍率反算失真（Base 校准不出来）。
// 取不到数据时给空数组，前端据此隐藏该区块，不会因少字段而整页崩。
func (s *Server) walletSpendTiers(uid int, todayStart, monthStart string) map[string]any {
	level := s.walletUserLevel(uid)
	todayRows, todayTotal, todayCross := s.App.SpendTiers(uid, level, todayStart)
	monthRows, monthTotal, monthCross := s.App.SpendTiers(uid, level, monthStart)
	return map[string]any{
		"level":        level,
		"today":        todayRows,
		"today_total":  todayTotal,
		"today_cross":  todayCross,
		"month":        monthRows,
		"month_total":  monthTotal,
		"month_cross":  monthCross,
		"factor_table": app.CrossTierFactorTable(),
	}
}

// walletSpendTiersCached 带 30 秒进程内缓存的 walletSpendTiers
//
// 与 walletSpent 同源：两者都是 balance_logs 的历史累计聚合，秒级变化对展示
// 没有意义，而 SpendTiers 每个时间段都要按 (source_id, model) 聚合一遍
// （实测 184ms 那条 GROUP BY 就是它）。缓存键、TTL 与「为什么不缓余额」
// 的理由统一见 walletAggTTL（userwallet.go）。
//
// 为什么不把缓存写进 walletSpendTiers 本身：那个函数是纯组装（读等级 + 两次
// SpendTiers），保持无副作用更容易在别处复用；缓存作为装饰器单独一层，
// 命中/回源的路径一眼可读。
func (s *Server) walletSpendTiersCached(uid int, todayStart, monthStart string) map[string]any {
	key := "wallet:tiers:" + strconv.Itoa(uid)
	if v, ok := s.App.L1Get(key); ok {
		if m, ok := v.(map[string]any); ok {
			return m
		}
	}
	m := s.walletSpendTiers(uid, todayStart, monthStart)
	s.App.L1Set(key, m, walletAggTTL)
	return m
}

// walletUserLevel 该用户**跨档倍率的基准档位**（0..3），读不到按 0 处理。
//
// ## 2026-12-05 改造：基准从 users.level 换成密钥档位
//
// 计费侧（app.ClientTierLevel）已经改成「密钥生效档位」，钱包页若还用
// users.level（只有 0/1）反算，会出现两个错：
//
//	① 用户的 cross_tier 标记与真实扣费口径不一致
//	② 倍率反算出来的 Factor 与账单里的实际倍率对不上，
//	   用户看到「标记说跨档、金额却没加价」或反过来
//
// 所以这里取「该用户所有密钥里最高的那个生效档位」：
//
//	生效档位 = key_tiers | 有效额度包档位     （与 buildClient 同口径）
//
// 取最高而不是逐把密钥算：钱包是用户级视图，而倍率是密钥级的。
// 用户有多把不同档位的密钥时，用最高档当基准是**对用户有利**的方向
// （倍率更低、更少显示「你被加价了」）——展示口径宁可少报加价，
// 也不能凭空多报一个用户其实没付的金额。
//
// 为什么要容错而不是报错：等级只影响「是否标记为跨档」这一展示语义，
// 不影响任何金额（金额全部来自流水）。为了一个展示字段让整个钱包接口
// 失败是不划算的——读不到就按最低档，方向上是多提示而不是隐瞒。
func (s *Server) walletUserLevel(uid int) int {
	if uid <= 0 {
		return 0
	}
	rows, err := s.App.DB.Query(
		"SELECT key_tiers, key_type FROM client_keys WHERE user_id = ?", uid)
	if err != nil {
		return 0
	}
	extra := s.App.UserExtraTierMask(uid)
	best := 0
	for _, row := range rows {
		// KeyTierMask 负责 key_tiers 缺失时按 key_type 兜底推导
		mask := app.KeyTierMask(row) | extra
		if lv := app.SingleTierOf(mask); lv > best {
			best = lv
		}
	}
	return best
}
