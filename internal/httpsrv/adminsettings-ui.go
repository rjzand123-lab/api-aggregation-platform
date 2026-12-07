// 管理端：界面显示设置（route=ui_display_settings / ui_display_set）。
//
// 目前是四组——内容区字号 / 导航栏字号 / 标题字号 / 行距。它们的**生效**不在这里：
// 真正的取值由 /ui-scale.css 动态输出（见 ui-scale.go 与 ui-scale-css.go），
// 本文件只负责读写 settings 表里那四个 key。
//
// 为什么读写拆成两个 handler 而不是塞进 admincoresettings.go：
// 那个文件已 205 行（宽容区内），再加一对读写就逼近 240 死线；而「字号/行距」
// 与「会话/注册/营销」不是同一业务域，独立成文件反而更好找。
package httpsrv

import (
	"net/http"
)

// adminSettingsUIDisplaySettings ui_display_settings 路由分支：读界面显示设置
//
// 回给前端的是**实际生效值**（经 uiScaleResolve，含旧 key 回退），不是库里
// 存的原始字符串：库里是未知值（手改库、旧版本遗留）时 /ui-scale.css 会回落到
// 默认档，这里也必须回同一档，否则设置页的单选框会显示「一个都没选中」，
// 管理员以为配置丢了。
//
// options 按组的 field 分桶给，前端不硬编码任何档位：加一档或改 px 只动后端一张表。
func (s *Server) adminSettingsUIDisplaySettings(w http.ResponseWriter, r *http.Request, _ string, _ *session) {
	get := s.settingsGetter()
	out := make(map[string]any, len(uiScaleGroups)+1)
	for k, v := range uiScaleEffective(get) {
		out[k] = v
	}
	opts := make(map[string]any, len(uiScaleGroups))
	for i := range uiScaleGroups {
		g := &uiScaleGroups[i]
		list := make([]map[string]any, 0, len(g.Opts))
		for _, o := range g.Opts {
			list = append(list, map[string]any{
				"key":   o.Key,
				"label": o.Label,
				// px 描述直接来自同一张表，设置页在选项旁显示它；
				// 前端若自己拼「正文 12px」这种文案，调 px 时两处必然漂移。
				"px": o.Px,
			})
		}
		opts[g.Field] = list
	}
	out["options"] = opts
	apiOK(w, out)
}

// adminSettingsUIDisplaySet ui_display_set 路由分支：保存界面显示设置
//
// 三项（字号三组）+ 行距一次提交，但**逐字段独立校验**：某个字段非法只拒绝
// 该字段，其余照常落库，响应里用 rejected 说明哪些被拒。
//
// 为什么不是「一个非法就整批拒绝」：这三项在界面上是同一个保存按钮，但彼此
// 完全独立——导航栏字号写错不该连带把已经调好的标题字号一起丢掉。前端一次
// 提交四个值，若整批回滚，管理员点保存后看到「保存失败」，改对的那些也没了，
// 只能反复试。逐字段拒绝至少保住合法的部分，且 rejected 让前端能明确提示。
//
// 白名单之外的值一律不落库：字号是全站观感，写成任意字符串会让 /ui-scale.css
// 回落到默认档，表现为「保存成功但没变化」，比直接报错更难排查。
func (s *Server) adminSettingsUIDisplaySet(w http.ResponseWriter, r *http.Request, _ string, _ *session) {
	body, err := decodeJSONBody(r)
	if err != nil {
		apiErr(w, "请求体必须是合法的 JSON", 400)
		return
	}
	saved := make(map[string]any, len(uiScaleGroups))
	rejected := make([]string, 0, len(uiScaleGroups))
	changed := 0
	for i := range uiScaleGroups {
		g := &uiScaleGroups[i]
		// 字段没传 = 这次不改这一组。不把「没传」当非法，也不写成默认值：
		// 前端若只提交改动过的项，缺的字段必须保持原状。
		raw, present := body[g.Field]
		if !present {
			continue
		}
		key, _ := raw.(string)
		if _, ok := g.option(key); !ok {
			rejected = append(rejected, g.Field)
			continue
		}
		if err := s.App.SettingPut(g.Key, key); err != nil {
			apiErr(w, "保存失败", 500)
			return
		}
		changed++
	}
	if changed == 0 && len(rejected) > 0 {
		apiErr(w, "未知的字号档位", 400)
		return
	}
	// 回实际生效值：让前端保存后能直接拿它刷新单选状态，不用再读一次接口。
	for k, v := range uiScaleEffective(s.settingsGetter()) {
		saved[k] = v
	}
	apiOK(w, map[string]any{"saved": saved, "rejected": rejected})
}
