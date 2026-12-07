// 后台「额度包用尽口径」设置（2026-12-06）。
//
// ## 为什么单独一条路由而不是塞进 quality_settings
//
// quality_settings 那一组是「模型质量防护开关」（上下文/协议/参数），
// 语义是「技术上怎么保护」。本项是**产品规则**——三项额度能不能互相
// 顶替，直接决定用户什么时候被停。混进那一组会让运营以为它只是个
// 技术开关，随手就切了。
//
// ## 两个动作
//
//	part_exhaust_settings（只读）  当前口径 + 累计分歧计数 + 起点
//	part_exhaust_set（写）        只接受 0 / 1
//
// 写入必须走 SettingPut：它会立即失效 L1，管理员切完不必等缓存过期；
// 判定层则等下一次调度器同步（最迟一分钟，见 partexhaust_policy.go）。
package httpsrv

import (
	"net/http"

	"aiapigo/internal/app"
	"aiapigo/internal/app/usergrant"
)

// partExhaustOption 下拉选项（后端下发，前端不硬编码文案）
//
// 文案放后端：口径的措辞是产品口径的一部分，前端硬编码会在后端调整
// 措辞时出现两套说法（用户端文档与后台下拉互相矛盾）。
func partExhaustOptions() []map[string]any {
	return []map[string]any{
		{"v": int(usergrant.PolicyAnyPart), "label": "任一项满即用尽（默认，安全优先）",
			"note": "三项独立扣减，任一项为 0 就停。不会出现「某项早已为 0 却还在放行」，" +
				"代价是偏科用户极早停摆（纯输出用户只跑 1.5% 额度）。"},
		{"v": int(usergrant.PolicyTotal), "label": "等价总量用尽（友好，有风险窗口）",
			"note": "三项折算等价总量，扣完才停。偏科用户体感与「买了多少 token」一致；" +
				"代价是某项为 0 后仍会放行，该次用量扣不进任何批次（未覆盖量）。"},
	}
}

// adminSettingsExtPartExhaustSettings part_exhaust_settings 路由分支（只读）
func (s *Server) adminSettingsExtPartExhaustSettings(w http.ResponseWriter, r *http.Request) {
	st := s.App.PartExhaustStats()
	st["options"] = partExhaustOptions()
	// 当前库里存的值（可能与生效值不同：判定层最迟一分钟才同步）
	st["saved"] = s.App.SettingGet(app.SettingKeyPartExhaustPolicy, "")
	apiOK(w, st)
}

// adminSettingsExtPartExhaustSet part_exhaust_set 路由分支（写）
//
// ## 只接受 0 / 1
//
// 与判定侧 ParsePartExhaustPolicy 同源校验：写入侧不拦，脏值就会进库，
// 而判定侧只能回落 + 打告警。在入口拦住比事后看日志好得多。
func (s *Server) adminSettingsExtPartExhaustSet(w http.ResponseWriter, r *http.Request) {
	body, err := decodeJSONBody(r)
	if err != nil {
		apiErr(w, "请求体必须是合法的 JSON", 400)
		return
	}
	raw, ok := body["policy"]
	if !ok {
		apiErr(w, "缺少 policy", 400)
		return
	}
	n, isNum := toNumber(raw)
	if !isNum {
		apiErr(w, "policy 必须是数字", 400)
		return
	}
	if _, valid := usergrant.ParsePartExhaustPolicy(app.Itoa(n)); !valid {
		apiErr(w, "policy 只接受 0（任一项满即用尽）或 1（等价总量用尽）", 400)
		return
	}
	if err := s.App.SettingPut(app.SettingKeyPartExhaustPolicy, app.Itoa(n)); err != nil {
		apiErr(w, "保存失败", 500)
		return
	}
	// 立即同步一次：让后台在同一个响应里就能看到「已生效」，
	// 否则管理员会看到下拉改了、上面的「当前生效」还是旧值，以为没保存上。
	s.App.SyncPartExhaustPolicy()
	st := s.App.PartExhaustStats()
	st["saved"] = app.Itoa(n)
	apiOK(w, st)
}
