// 每分钟限速的等级默认值设置（后台可改）。
//
// 从 adminsettings.go 拆出：加这段会让原文件超 200 行目标线。
// 职责单一——只读写 rpm_level_0..3 四个键，其余设置不在此处。
//
// IP 维度**没有独立配置**：它与账号维度共用同一个等级阈值
// （口径见 app/rpmlimit.go），所以这里不需要、也不应该多一个输入框。
package httpsrv

import (
	"net/http"

	"aiapigo/internal/app"
)

// rpmLevelKeys 各**档位**的 settings 键（下标即档位序号 0..3）
//
// 与 app.rpmDefaults 的兜底值对应，但这里读的是**库里实际值**，
// 后台改了就立刻生效（5 秒 L1 缓存过期后）。
//
// ## 2026-12-08：从「两级用户」改回「四档」
//
// 需求方原话：「限速的话，最高级把限速降一降。10 20 30 45 差不多」。
//
// 用户等级已恒定为 1，限速改为按**生效档位**取（见 app/rpmtier.go）。
// 所以四个键全部重新启用，键名不变（rpm_level_0..3），
// 但语义从「第 N 级用户」变成「第 N 档」。
//
// 键名不改的理由：settings 表里已有 rpm_level_2 / rpm_level_3 的历史值，
// 改键名等于把管理员以前的配置一次性作废，且无法回滚。
var rpmLevelKeys = []string{
	app.SettingRPMLevelPrefix + "0",
	app.SettingRPMLevelPrefix + "1",
	app.SettingRPMLevelPrefix + "2",
	app.SettingRPMLevelPrefix + "3",
}

// rpmTierNames 四个档位的展示名（与 app.TierName 同字，不另造一套）
//
// 不能再用 app.LevelName：那是「免费/付费」两级，按下标取 i=2 会拿到
// 越界兜底的「免费」，页面上出现两个「免费」框，管理员分不清改的是哪个。
func rpmTierNames() []string {
	return []string{app.TierName(0), app.TierName(1), app.TierName(2), app.TierName(3)}
}

// adminSettingsRPMSettings 读取各级别每分钟默认上限
func (s *Server) adminSettingsRPMSettings(w http.ResponseWriter, r *http.Request) {
	out := map[string]any{}
	for level, key := range rpmLevelKeys {
		// -1 表示不限，其余为每分钟次数
		out[key] = s.App.RPMLevelDefault(level)
	}
	// 附带等级名称，前端不必再硬编码一份。
	//
	// **必须按下标顺序生成，不能用 map 遍历**（2026-12-06 修）。
	//
	// 原实现是 `for level := range rpmLevelKeys`，而 rpmLevelKeys 是 map：
	// Go 的 map 遍历顺序是随机的（实测 50 次里约 5 次顺序相反）。
	// 前端拿到 level_names 后按下标去对应 rpm_level_N 输入框，顺序一乱
	// 标签与实际键位就错开——管理员以为改了「付费」档，实际写进了
	// 「免费」档，接口却回「已保存」。这类 bug 只在部分请求里出现，
	// 排查时看代码完全正常，是最难查的一类。
	//
	// 现在按 0..N-1 显式取值：顺序稳定，且新增等级只需改 rpmLevelKeys。
	names := rpmTierNames()
	out["level_names"] = names
	apiOK(w, out)
}

// adminSettingsRPMSet 保存各级别每分钟默认上限
//
// 取值范围：-1（不限）或 1..100000。**拒绝 0**——0 在密钥字段里表示
// 「按等级默认」，但在等级默认值这里没有意义（等级默认值不能是"跟随等级"），
// 会让整条链路自指。要表达不限请用 -1。
func (s *Server) adminSettingsRPMSet(w http.ResponseWriter, r *http.Request) {
	body, _ := decodeJSONBody(r)

	// **先把全部键校验完，再统一写入**（2026-12-02 修正）。
	//
	// 原实现是「校验一个写一个」：四个等级键逐个校验并立即落库，
	// 任一键校验失败时前面几个**已经写进库了**，接口却返回 400。
	// 管理员看到「保存失败」，实际配置已被部分修改——这类半截写入排查起来极难。
	//
	// 现在：两轮循环，第一轮只校验并暂存，第二轮才落库。
	pending := make(map[string]int, len(rpmLevelKeys))
	for _, key := range rpmLevelKeys {
		v, ok := body[key]
		if !ok || v == nil {
			continue
		}
		n := appInt(body, key)
		if msg := rpmLimitInvalidMsg(n); msg != "" {
			apiErr(w, msg, 400)
			return
		}
		pending[key] = n
	}

	saved := make(map[string]any, len(pending))
	for key, n := range pending {
		if err := s.App.SettingPut(key, app.Itoa(n)); err != nil {
			apiErr(w, "保存失败", 500)
			return
		}
		saved[key] = n
	}
	apiOK(w, saved)
}

// rpmLimitInvalidMsg 校验单个每分钟上限取值；合法返回空串
//
// 规则：-1（不限）或 1..100000。
//
// 拒绝 0 的理由：0 在密钥字段里表示「按等级默认」，但在等级的
// 默认值这里没有可跟随的对象，会让链路自指。要表达不限请用 -1。
func rpmLimitInvalidMsg(n int) string {
	if n == 0 {
		return "每分钟上限不能为 0；不限请填 -1"
	}
	if n < -1 {
		return "每分钟上限最小为 -1（不限）"
	}
	if n > 100000 {
		return "每分钟上限过大（上限 100000）"
	}
	return ""
}
