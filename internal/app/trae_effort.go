// Trae 反代协议：思考档位解析（六档映射/模型声明/客户端偏好降到可用档）。
// 从 trae.go 拆出（原文件超 600 代码行硬上限）。
package app

import (
	"encoding/json"
	"strings"
)

// traeEffortLevel 本站四档 → Trae 线上档位；nil 表示不设置
// 详细决策记录已移入知识库与提交说明。
func traeEffortLevel(effort string) *string {
	e := strings.ToLower(strings.TrimSpace(effort))
	if e == "" {
		return nil
	}
	m := map[string]string{
		// 本站四档
		"off": "light", "low": "light", "high": "high", "max": "extra_high",
		// 线上值直通（客户端可能已经用了上游词表）
		"light": "light", "extra_high": "extra_high",
		// 六档直通：模型声明的 medium / minimal / xhigh 不再被压成相邻档
		"minimal": "minimal", "medium": "medium", "xhigh": "xhigh",
		// 各家方言归一
		"none": "light", "min": "light", "minimum": "light",
		"mid": "medium", "normal": "medium", "standard": "medium",
		"maximum": "extra_high", "high_plus": "extra_high",
	}
	if v, ok := m[e]; ok {
		return &v
	}
	return nil
}

// traeEffortResolve 结合模型声明的档位解析最终要发给上游的档位。
// 解析（traeEffortDeclared）与决策（traeEffortPick）分开，是为了让决策能脱离
// 数据库单测——声明来自 model_meta，单测不该为此起一个真库。
func (a *App) traeEffortResolve(src map[string]any, upstreamModel, function string, requested *string) *string {
	available, def := traeEffortDeclared(a.traeModelEffortJSON(src, upstreamModel), function)
	return traeEffortPick(available, def, requested, a.traePreferLightEffort())
}

// traeEffortDeclared 从模型声明的 JSON 里取出可用档位与默认档。
//
// by_function 优先于顶层 options：同一个模型在不同槽位（如 solo_agent）声明的
// 能力不同，顶层 options 是兜底，只有该函数没声明时才用。
func traeEffortDeclared(declaredJSON, function string) ([]string, *string) {
	if declaredJSON == "" {
		return nil, nil
	}
	var available []string
	var def *string
	var declared struct {
		Options    []any                      `json:"options"`
		Default    string                     `json:"default"`
		ByFunction map[string]json.RawMessage `json:"by_function"`
	}
	if json.Unmarshal([]byte(declaredJSON), &declared) != nil {
		return nil, nil
	}
	fn := strings.TrimSpace(function)
	if fn != "" {
		if raw, ok := declared.ByFunction[fn]; ok {
			var cfg struct {
				SupportThinking bool   `json:"support_thinking"`
				Options         []any  `json:"options"`
				DefaultLevel    string `json:"default_level"`
			}
			if json.Unmarshal(raw, &cfg) == nil && cfg.SupportThinking {
				available = toStringJP(cfg.Options)
				if cfg.DefaultLevel != "" {
					d := cfg.DefaultLevel
					def = &d
				}
			}
		}
	}
	if len(available) == 0 {
		available = toStringJP(declared.Options)
	}
	if def == nil && declared.Default != "" {
		d := declared.Default
		def = &d
	}
	return available, def
}

// traeNativeLevels Trae agent-v3 上游**实际接受**的原生档位。
//
// 实测与两个公开反代（trae2api-hub / Trae2api-cn）一致：create_agent_task
// 只认 light / high / extra_high 三档，且对不认识的值静默忽略——发了等于没发，
// 模型回落到默认档（往往偏高）长时间思考。所以最终值必须落在这三档里。
var traeNativeLevels = map[string]bool{"light": true, "high": true, "extra_high": true}

// traeClampNative 把任意档位值收敛到 Trae 原生三档；无法识别时返回 ""。
func traeClampNative(v string) string {
	e := strings.ToLower(strings.TrimSpace(v))
	if traeNativeLevels[e] {
		return e
	}
	switch e {
	case "off", "none", "min", "minimum", "light", "low", "minimal":
		return "light"
	case "medium", "mid", "normal", "standard", "high", "auto", "default":
		return "high"
	case "xhigh", "extra_high", "extrahigh", "extra-high", "max", "maximum", "highest", "ultra", "high_plus":
		return "extra_high"
	}
	return ""
}

// traeEffortPick 纯函数：给定模型声明的可用档位 + 客户端请求，算出最终档位。
// available 为空表示模型没有档位声明，此时回退静态映射（改造前行为）。
func traeEffortPick(available []string, def, requested *string, preferLight bool) *string {
	out := traeEffortPickRaw(available, def, requested, preferLight)
	if out == nil {
		return nil
	}
	if v := traeClampNative(*out); v != "" {
		return &v
	}
	return out
}

// traeEffortPickRaw 原始决策（未收敛到原生三档），由 traeEffortPick 收尾。
func traeEffortPickRaw(available []string, def, requested *string, preferLight bool) *string {
	if v, ok := traeForcedLight(requested, available, preferLight); ok {
		return &v
	}

	// 未声明：回退静态映射，等同于改造前行为
	if len(available) == 0 {
		if requested == nil {
			return nil
		}
		return traeEffortLevel(*requested)
	}

	contains := func(list []string, v string) bool {
		for _, x := range list {
			if x == v {
				return true
			}
		}
		return false
	}

	// 客户端没指定：用声明的默认档；默认不可用则取最低档
	if requested == nil || strings.TrimSpace(*requested) == "" {
		if def != nil && contains(available, *def) {
			return def
		}
		v := available[0]
		return &v
	}

	canon := strings.ToLower(strings.TrimSpace(*requested))
	prefs := map[string][]string{
		"low": {"light", "low"}, "minimal": {"light", "low"}, "min": {"light", "low"},
		"medium": {"high", "medium"}, "high": {"high", "medium"},
		"xhigh": {"extra_high", "xhigh", "high"}, "max": {"extra_high", "xhigh", "high"},
		"maximum": {"extra_high", "xhigh", "high"},
		"none":    {"light"}, "off": {"light"},
		"light": {"light"}, "extra_high": {"extra_high"},
	}
	pref := prefs[canon]
	if pref == nil {
		if mapped := traeEffortLevel(canon); mapped != nil {
			pref = []string{*mapped}
		}
	}
	if pref != nil {
		for _, p := range pref {
			if contains(available, p) {
				v := p
				return &v
			}
		}
	}
	// 完全无法识别：回到声明默认档（比按高低瞎猜更可预测）
	if canon == "" || pref == nil {
		if def != nil && contains(available, *def) {
			return def
		}
		v := available[0]
		return &v
	}
	// 偏好全不命中：按原生档位高低取最接近的
	order := map[string]int{"light": 0, "low": 0, "medium": 1, "high": 1, "extra_high": 2, "xhigh": 2}
	wantRank := map[string]int{
		"low": 0, "minimal": 0, "min": 0, "none": 0, "off": 0,
		"medium": 1, "high": 1, "xhigh": 2, "max": 2, "maximum": 2,
	}
	best := available[0]
	bestDiff := 1 << 30
	wr := wantRank[canon]
	for _, av := range available {
		d := order[av] - wr
		if d < 0 {
			d = -d
		}
		if d < bestDiff {
			bestDiff = d
			best = av
		}
	}
	return &best
}

// traeModelEffortJSON 读取当前模型的思考档位声明
//
// model_meta 按「目录写法」存，而这里拿到的是已映射后的上游名，
// 因此同时用上游名与反查 model_map 得到的目录名各查一次。
func (a *App) traeModelEffortJSON(src map[string]any, upstreamModel string) string {
	sid := intOf(src, "id")
	if sid <= 0 || upstreamModel == "" {
		return ""
	}
	candidates := []string{upstreamModel}
	modelMap := jsonMap(strOf(src, "model_map"))
	for alias, up := range modelMap {
		if up == upstreamModel {
			candidates = append(candidates, alias)
		}
	}
	if len(candidates) == 0 {
		return ""
	}
	placeholders := strings.TrimSuffix(strings.Repeat("?,", len(candidates)), ",")
	args := make([]any, 0, len(candidates)+1)
	args = append(args, sid)
	for _, c := range candidates {
		args = append(args, c)
	}
	row, err := a.DB.QueryRow(
		"SELECT effort_json FROM model_meta WHERE source_id = ? AND model_id IN ("+placeholders+
			") AND effort_json IS NOT NULL AND effort_json <> '' LIMIT 1", args...)
	if err != nil || row == nil {
		return ""
	}
	return strOf(row, "effort_json")
}
