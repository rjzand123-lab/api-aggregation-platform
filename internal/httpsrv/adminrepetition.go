// 复读熔断设置（后台可调）
//
// ## 2026-12-02 判据变更
//
// 参数含义整体换了，键名保持不变（存量配置平滑过渡，不需要数据迁移）：
//
//	rep_window    滚动窗口字符数       默认 4000
//	rep_unit_min  候选单元最短长度     默认 2
//	rep_unit_max  候选单元最长长度     默认 60
//	rep_trigger   连续重复多少字符算死循环  默认 300  ← 含义变了
//
// 旧含义是「同一短句重复几次」（默认 6 次），对短单元过于敏感：
// Markdown 表格分隔行、分隔线、ASCII 边框全被误砍。新含义是「连续重复
// 覆盖的字符总长度」，正常输出恒为 0、死循环迅速累积到几百字符。
// 详见 internal/app/repetition_run.go 文件头。
//
// 为什么仍可调：误伤与漏检的平衡依赖模型与业务场景——
//
//	小模型容易复读         → 阈值调低（如 150）更早截断，省上游额度
//	输出代码/表格的密钥     → 阈值调高（如 600）容忍更长的合法重复结构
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
	{"rep_window", 600, 20000, app.RepeatRunWindow, "滚动窗口字符数（只检测最近这段输出）"},
	{"rep_unit_min", 1, 20, app.RepeatRunUnitMin, "候选重复单元的最短长度（字符）"},
	{"rep_unit_max", 1, 200, app.RepeatRunUnitMax, "候选重复单元的最长长度（字符）"},
	{"rep_trigger", 100, 5000, app.RepeatRunMinRun, "连续重复多少字符即判定死循环（正文与思维链各自独立判定）"},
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
	eff := s.App.RunConfigFromSettings()
	apiOK(w, map[string]any{
		"items":     list,
		"effective": effectiveRep(eff),
	})
}

// adminRepetitionSet 保存复读熔断设置
//
// 逐项夹紧到合法范围：后台填错不该让检测完全失效
// （例如 window 太小会让死循环累积不到阈值、trigger 太小会把正常文本砍掉）。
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
		if err := s.App.SettingPut(spec.Key, app.Itoa(n)); err != nil {
			apiErr(w, "保存 "+spec.Key+" 失败", 500)
			return
		}
		saved[spec.Key] = n
	}
	eff := s.App.RunConfigFromSettings()
	apiOK(w, map[string]any{
		"saved":     saved,
		"effective": effectiveRep(eff),
	})
}

// effectiveRep 把生效参数转成前端字段名
//
// 字段名保持与旧版一致（window/unit_min/unit_max/trigger），
// 前端徽标不需要改；trigger 的语义已从「次数」变成「字符数」。
func effectiveRep(cfg app.RunConfig) map[string]any {
	return map[string]any{
		"window":   cfg.Window,
		"unit_min": cfg.UnitMin,
		"unit_max": cfg.UnitMax,
		"trigger":  cfg.MinRun,
	}
}
