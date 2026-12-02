// 每分钟限速的等级默认值设置（后台可改）。
//
// 从 adminsettings.go 拆出：加这段会让原文件超 200 行目标线。
// 职责单一——只读写 rpm_level_0..3 与 rpm_ip_limit 这几个键，其余设置不在此处。
package httpsrv

import (
	"net/http"

	"aiapigo/internal/app"
)

// rpmLevelKeys 各级别的 settings 键（下标即 level）
//
// 与 app.rpmDefaults 的兜底值对应，但这里读的是**库里实际值**，
// 后台改了就立刻生效（5 秒 L1 缓存过期后）。
var rpmLevelKeys = []string{
	app.SettingRPMLevelPrefix + "0",
	app.SettingRPMLevelPrefix + "1",
	app.SettingRPMLevelPrefix + "2",
	app.SettingRPMLevelPrefix + "3",
}

// adminSettingsRPMSettings 读取各级别每分钟默认上限
func (s *Server) adminSettingsRPMSettings(w http.ResponseWriter, r *http.Request) {
	out := map[string]any{}
	for level, key := range rpmLevelKeys {
		// -1 表示不限，其余为每分钟次数
		out[key] = s.App.RPMLevelDefault(level)
	}
	// 附带等级名称，前端不必再硬编码一份
	names := make([]string, 0, len(rpmLevelKeys))
	for level := range rpmLevelKeys {
		names = append(names, app.LevelName(level))
	}
	out["level_names"] = names
	// IP 维度阈值（2026-12-02 新增）：与等级维度并列，但语义不同——
	// 它是「同一出口整体能打多少」，不分等级，见 app/rpmlimit.go。
	out[app.SettingRPMIPPrefix] = s.App.RPMIPLimit()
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
	// 原实现是「校验一个写一个」，于是 IP 维度（排在最后）校验失败时，
	// 前面四个等级键**已经写进库了**，接口却返回 400。管理员看到「保存失败」，
	// 实际配置已被部分修改——这类半截写入排查起来极难，必须避免。
	//
	// 现在：两轮循环，第一轮只校验并暂存，第二轮才落库。
	// 校验函数提取为 rpmLimitValid，等级与 IP 共用同一套规则。
	pending := make(map[string]int, len(rpmLevelKeys)+1)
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
	// IP 维度阈值：规则与等级维度一致，但**允许单独提交**——
	// 管理员只改 IP 阈值时不必重复提交四个等级键。
	if v, ok := body[app.SettingRPMIPPrefix]; ok && v != nil {
		n := appInt(body, app.SettingRPMIPPrefix)
		if msg := rpmLimitInvalidMsg(n); msg != "" {
			apiErr(w, msg, 400)
			return
		}
		pending[app.SettingRPMIPPrefix] = n
	}

	saved := make(map[string]any, len(pending))
	for key, n := range pending {
		if err := s.App.SettingPut(key, itoa(n)); err != nil {
			apiErr(w, "保存失败", 500)
			return
		}
		saved[key] = n
	}
	apiOK(w, saved)
}

// rpmLimitInvalidMsg 校验单个每分钟上限取值；合法返回空串
//
// 规则对等级维度与 IP 维度**完全一致**（-1 不限，1..100000），
// 提取成一处避免两份校验规则日后漂移。
//
// 拒绝 0 的理由：0 在密钥字段里表示「按等级默认」，但在等级/ IP 的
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
