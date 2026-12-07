// 管理端：界面显示设置（route=ui_display_settings / ui_display_set）。
//
// 目前只有一项——全站字号档位。它的**生效**不在这里：真正的取值由
// /ui-scale.css 动态输出（见 ui-scale.go），本文件只负责读写 settings 表里的
// ui_font_scale 这一行。
//
// 为什么读写拆成两个 handler 而不是塞进 admincoresettings.go：
// 那个文件已 205 行（宽容区内），再加一对读写就逼近 240 死线；而「字号」
// 与「会话/注册/营销」不是同一业务域，独立成文件反而更好找。
package httpsrv

import (
	"net/http"
)

// adminSettingsUIDisplaySettings ui_display_settings 路由分支：读界面显示设置
//
// 回给前端的是**实际生效值**：库里存了未知值（手改库、旧版本遗留）时，
// /ui-scale.css 会回落到默认档，这里也必须回同一档，否则设置页的单选框
// 会显示「一个都没选中」，管理员以为配置丢了。
func (s *Server) adminSettingsUIDisplaySettings(w http.ResponseWriter, r *http.Request, _ string, _ *session) {
	spec := uiFontScaleFind(s.App.SettingGet("ui_font_scale", uiFontScaleDefault))
	opts := make([]map[string]any, 0, len(uiFontScaleSpecs))
	for _, x := range uiFontScaleSpecs {
		opts = append(opts, map[string]any{
			"key":   x.Key,
			"label": x.Label,
			// 设置页要在选项旁显示「正文多少 px」，取值直接来自同一张表，
			// 前端不硬编码——否则加档位/调 px 时两处会漂移。
			"fs1": x.FS[0],
		})
	}
	apiOK(w, map[string]any{
		"font_scale": spec.Key,
		"options":    opts,
	})
}

// adminSettingsUIDisplaySet ui_display_set 路由分支：保存界面显示设置
//
// 只接受白名单里的档位：字号是全站观感，写成任意字符串会让 /ui-scale.css
// 回落到默认档，表现为「保存成功但没变化」，比直接报错更难排查。
func (s *Server) adminSettingsUIDisplaySet(w http.ResponseWriter, r *http.Request, _ string, _ *session) {
	body, err := decodeJSONBody(r)
	if err != nil {
		apiErr(w, "请求体必须是合法的 JSON", 400)
		return
	}
	key := strOf(body, "font_scale")
	valid := false
	for _, spec := range uiFontScaleSpecs {
		if spec.Key == key {
			valid = true
			break
		}
	}
	if !valid {
		apiErr(w, "未知的字号档位", 400)
		return
	}
	if err := s.App.SettingPut("ui_font_scale", key); err != nil {
		apiErr(w, "保存失败", 500)
		return
	}
	apiOK(w, map[string]any{"font_scale": key})
}
