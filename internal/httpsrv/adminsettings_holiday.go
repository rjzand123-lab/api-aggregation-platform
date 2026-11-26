// 管理端设置：节假日空闲时段半价开关（2026-11-27）。
//
// 需求：仅国庆与春节两个假期的**空闲时段**，单价在源配置的谷价基础上
// 再乘 0.5。开关三态：off / deepseek（默认）/ all。
//
// 为什么单独成文件而不是塞进 adminsettings.go：那个文件已经承担
// 质量/载荷/CDN/调试日志四组设置，再并入节假日会超 200 行硬上限，
// 且节假日是「计费」而不是「质量保障」语义，职责不同。
package httpsrv

import (
	"net/http"

	"aiapigo/internal/app"
)

// holidaySpec 节假日半价的合法取值与说明
var holidaySpec = []struct {
	V   string
	Lbl string
}{
	{app.HolidayHalfOffDeepSeek, "仅 DeepSeek 模型（默认）"},
	{app.HolidayHalfOffAll, "全站所有模型"},
	{app.HolidayHalfOffOff, "关闭"},
}

// adminSettingsHolidaySettings holiday_settings 路由分支：读当前配置
func (s *Server) adminSettingsHolidaySettings(w http.ResponseWriter, r *http.Request) {
	mode := s.App.SettingGet(app.SettingHolidayHalfOff, app.HolidayHalfOffDeepSeek)
	valid := false
	for _, spec := range holidaySpec {
		if spec.V == mode {
			valid = true
			break
		}
	}
	if !valid {
		// 库里是脏值时按实际生效值（deepseek）回给前端，
		// 避免界面显示一个后端并不认识的值
		mode = app.HolidayHalfOffDeepSeek
	}
	apiOK(w, map[string]any{
		"mode":     mode,
		"options":  holidayOpts(),
		"holidays": s.App.BillingHolidaysRaw(),
		"note":     "仅国庆（10-01~10-07）与春节生效；春节需在此表按年填写假期日期，不做公历推算",
	})
}

// adminSettingsHolidaySet holiday_set 路由分支：保存配置
//
// 只接受白名单取值：这是直接影响计费的开关，脏值必须拒绝而不是
// 静默回落——静默回落会让管理员以为「保存成功了」，实际配置没生效。
func (s *Server) adminSettingsHolidaySet(w http.ResponseWriter, r *http.Request) {
	body, err := decodeJSONBody(r)
	if err != nil {
		apiErr(w, "请求体必须是合法的 JSON", 400)
		return
	}
	saved := map[string]any{}

	// ① 模式
	if raw, ok := body["mode"]; ok {
		mode := rawString(raw)
		valid := false
		for _, spec := range holidaySpec {
			if spec.V == mode {
				valid = true
				break
			}
		}
		if !valid {
			apiErr(w, "mode 取值非法（仅支持 deepseek / all / off）", 400)
			return
		}
		if err := s.App.SettingPut(app.SettingHolidayHalfOff, mode); err != nil {
			apiErr(w, "保存失败", 500)
			return
		}
		saved["mode"] = mode
	}

	// ② 节假日日期表
	if raw, ok := body["holidays"]; ok {
		text := rawString(raw)
		if msg := s.App.SettingPutHolidays(text); msg != "" {
			apiErr(w, msg, 400)
			return
		}
		saved["holidays"] = text
	}

	apiOK(w, saved)
}

// rawString 把 JSON 值转成字符串（仅接受字符串，其它类型返回空串）
//
// 不用 strOf 是因为它签名是 (map, key)，这里拿到的是已取出的单值。
// 只接受字符串：mode 与日期表都是文本，数字/对象属于非法输入，
// 转成空串后由调用方的白名单校验统一拒绝。
func rawString(v any) string {
	if s, ok := v.(string); ok {
		return s
	}
	return ""
}

// holidayOpts 选项列表（供前端渲染下拉，避免前后端各写一份）
func holidayOpts() []map[string]any {
	out := make([]map[string]any, 0, len(holidaySpec))
	for _, spec := range holidaySpec {
		out = append(out, map[string]any{"v": spec.V, "label": spec.Lbl})
	}
	return out
}
