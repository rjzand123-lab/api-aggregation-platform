// 每分钟限速的等级默认值设置（后台可改）。
//
// 从 adminsettings.go 拆出：加这段会让原文件超 200 行目标线。
// 职责单一——只读写 rpm_level_0..3 四个键，其余设置不在此处。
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
	apiOK(w, out)
}

// adminSettingsRPMSet 保存各级别每分钟默认上限
//
// 取值范围：-1（不限）或 1..100000。**拒绝 0**——0 在密钥字段里表示
// 「按等级默认」，但在等级默认值这里没有意义（等级默认值不能是"跟随等级"），
// 会让整条链路自指。要表达不限请用 -1。
func (s *Server) adminSettingsRPMSet(w http.ResponseWriter, r *http.Request) {
	body, _ := decodeJSONBody(r)
	saved := map[string]any{}
	for _, key := range rpmLevelKeys {
		v, ok := body[key]
		if !ok || v == nil {
			continue
		}
		n := appInt(body, key)
		if n == 0 {
			apiErr(w, "每分钟上限不能为 0；不限请填 -1", 400)
			return
		}
		if n < -1 {
			apiErr(w, "每分钟上限最小为 -1（不限）", 400)
			return
		}
		if n > 100000 {
			apiErr(w, "每分钟上限过大（上限 100000）", 400)
			return
		}
		if err := s.App.SettingPut(key, itoa(n)); err != nil {
			apiErr(w, "保存失败", 500)
			return
		}
		saved[key] = n
	}
	apiOK(w, saved)
}
