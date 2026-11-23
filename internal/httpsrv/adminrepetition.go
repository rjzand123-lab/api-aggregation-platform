// 复读熔断设置（后台可调）
//
// 为什么要可编辑：熔断的「误伤 vs 漏检」平衡高度依赖模型与业务场景，
// 而这些参数原本是编译期常量，改一个值就要重新编译部署。
//
//	小模型容易复读         → 阈值调低（如 trigger=4）及时截断，省上游额度
//	输出代码/表格的密钥     → 阈值调高（如 trigger=10）避免合法重复结构被误伤
//
// 现在改为运行时从 settings 读取，改完立即生效（下次流式请求即读新值），
// 不需要重启进程。参数语义与默认值见 internal/app/repetition_config.go。
package httpsrv

import (
	"net/http"

	"aiapigo/internal/app"
)

// repSpec 复读熔断参数规格：键、最小值、最大值、默认值、说明
var repSpec = []struct {
	Key     string
	Min     int
	Max     int
	Default int
	Label   string
}{
	{"rep_window", 100, 4000, app.RepetitionWindow, "滚动窗口字符数（只检测最近这段输出）"},
	{"rep_unit_min", 1, 20, app.RepetitionUnitMin, "候选重复单元的最短长度（字符）"},
	{"rep_unit_max", 1, 200, app.RepetitionUnitMax, "候选重复单元的最长长度（字符）"},
	{"rep_trigger", 3, 100, app.RepetitionTrigger, "同一短句连续重复达到该次数即判定复读"},
}

// adminRepetitionSettings 读当前复读熔断设置
//
// GET 语义：返回每个参数的当前值、取值范围、默认值与说明，
// 前端据此直接渲染表单，不需要在前端硬编码这些元信息。
func (s *Server) adminRepetitionSettings(w http.ResponseWriter, r *http.Request) {
	list := make([]map[string]any, 0, len(repSpec))
	for _, spec := range repSpec {
		cur := s.App.SettingInt(spec.Key, 0)
		if cur <= 0 {
			cur = spec.Default
		}
		list = append(list, map[string]any{
			"key":     spec.Key,
			"value":   cur,
			"default": spec.Default,
			"min":     spec.Min,
			"max":     spec.Max,
			"label":   spec.Label,
		})
	}
	// 附带「当前实际生效的参数」，让运营确认改动是否已生效
	effective := s.App.RepetitionConfig()
	apiOK(w, map[string]any{
		"items": list,
		"effective": map[string]any{
			"window":   effective.Window,
			"unit_min": effective.UnitMin,
			"unit_max": effective.UnitMax,
			"trigger":  effective.Trigger,
		},
	})
}

// adminRepetitionSet 保存复读熔断设置
//
// 逐项夹紧到合法范围：后台填错不该让检测完全失效
// （例如 window=0 会让窗口永远为空、trigger=1 会把正常文本都砍掉）。
func (s *Server) adminRepetitionSet(w http.ResponseWriter, r *http.Request) {
	body, err := decodeJSONBody(r)
	if err != nil {
		apiErr(w, "请求体必须是合法的 JSON", 400)
		return
	}
	saved := map[string]any{}
	for _, spec := range repSpec {
		v, ok := body[spec.Key]
		if !ok {
			continue
		}
		n := intOfAny(map[string]any{"v": v}, "v")
		if n < spec.Min {
			n = spec.Min
		}
		if n > spec.Max {
			n = spec.Max
		}
		if err := s.App.SettingPut(spec.Key, itoa(n)); err != nil {
			apiErr(w, "保存 "+spec.Key+" 失败", 500)
			return
		}
		saved[spec.Key] = n
	}
	effective := s.App.RepetitionConfig()
	apiOK(w, map[string]any{
		"saved": saved,
		"effective": map[string]any{
			"window":   effective.Window,
			"unit_min": effective.UnitMin,
			"unit_max": effective.UnitMax,
			"trigger":  effective.Trigger,
		},
	})
}
