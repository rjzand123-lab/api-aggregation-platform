// 异常交叉分析：把「单看都正常、交叉才露馅」的行为找出来（2026-12-11）。
//
// ## 为什么需要交叉，而不是再加一个单维判据
//
// 每一个单维信号都可能完全正常：
//
//	密钥 A 从 5 个不同网段调用 → 每个 IP 都是正常用户，单个看毫无异常
//	账号 U 有 3 个密钥同时活跃  → 一个用户有多台设备，也正常
//	某网段今天注册了 20 个号   → 可能是公司、学校、或者网吧
//
// 但「同一个密钥在 2 小时内从 5 个网段调用」就基本不可能是同一个人：
// 人在物理上换不了 5 个城市。**交叉的价值在于它排除了解释**，而不是
// 因为某个数字超了阈值。
//
// ## 三条线索各自排除什么
//
//	① 密钥多网段     排除「这是一个人的正常使用」→ 密钥被转卖/共享
//	② 账号多密钥异网段 排除「一台设备多开」      → 账号被多人共用
//	③ 同段批量注册   排除「这是巧合」            → 批量薅号
//
// ## 定位：只给线索，不自动处置
//
// 这三条**不得**用于自动封号或扣费。误报场景真实存在（出差开 VPN、
// 手机电脑切着用、公司/学校共用出口），而误封的代价是失去一个付费用户。
// 所以输出只有「值得看一眼的名单 + 判断依据」，处置由管理员决定。
//
// 判据里所有「网段」都按 /24（IPv4）与 /64（IPv6）算，与登录 IP 的
// 同段判断共用 SameIPSegment 的口径——同一套「算不算换了地方」的语义
// 不该有两份实现。
package httpsrv

import (
	"net/http"

	"aiapigo/internal/app"
)

// crossWindowHours 交叉分析默认回看小时数
//
// 2 小时是刻意选的：足够让「同一密钥被多人轮用」暴露（多人轮用的间隔通常
// 是分钟级），又短到「一个人上午在家、下午在公司」不会被误判。
const crossWindowHours = 2

// crossMinSegments 触发「多网段」提示的最少不同网段数
//
// 3 而不是 2：家宽 + 手机流量就正好是两个网段，这是**最常见**的正常情况
// （很多人电脑接宽带、手机用流量）。设成 2 会让绝大多数活跃用户上榜，
// 名单一长就没人看。3 才开始难以用「我自己的两台设备」解释。
const crossMinSegments = 3

// crossMinAccounts 同段批量注册的触发阈值
//
// 5 个账号：小区/公司共用出口时会自然出现几个，但 5 个新号在 24 小时内
// 从同一个 /24 注册，基本只能是批量操作。
const crossMinAccounts = 5

// crossRegisterHours 批量注册的回看小时数（比调用分析长）
//
// 用 24 小时而不是 2 小时：注册是低频动作，2 小时内出现 5 个新号会漏掉
// 「一天内分批注册」的手法。
const crossRegisterHours = 24

// clampHours 把「回看小时数」夹到 1~168（一周）区间
//
// 上限 168 而不是放开：这个查询要按网段归并窗口内的全部日志行，
// 回看一年等于对整张表做全表扫描，一个人点一下就能把库拖住。
// 传 0 或非法值时用默认值——空参数是最常见的调用形态，
// 不该因为没带参数就报错。
func clampHours(v int) int {
	if v <= 0 {
		return crossWindowHours
	}
	if v > 168 {
		return 168
	}
	return v
}

// adminCross 异常交叉分析路由分发
func (s *Server) adminCross(w http.ResponseWriter, r *http.Request, route string, _ *session) {
	switch route {
	case "cross":
		s.adminCrossOverview(w, r)
	case "cross_key":
		s.adminCrossKeyDetail(w, r)
	}
}

// adminCrossOverview 三条线索的总览
func (s *Server) adminCrossOverview(w http.ResponseWriter, r *http.Request) {
	hours := clampHours(app.AtoiSafe(r.URL.Query().Get("hours")))
	apiOK(w, map[string]any{
		"hours": hours,
		// 三条线索各自独立：某一条查失败不影响另外两条（各自返回空数组）。
		// 全部包在一个响应里，是为了让管理员一次看到全景，
		// 而不是点三次标签页才拼出「这个账号在三个维度上都不干净」。
		"keys":      s.crossKeySegments(hours),
		"accounts":  s.crossAccountKeys(hours),
		"registers": s.crossRegisterBursts(),
		"thresholds": map[string]any{
			"min_segments":    crossMinSegments,
			"min_accounts":    crossMinAccounts,
			"register_hours":  crossRegisterHours,
			"segment_desc":    "IPv4 按 /24、IPv6 按 /64 归并",
		},
	})
}
