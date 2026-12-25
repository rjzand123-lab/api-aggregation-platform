// /v1/models 的思考档位输出。
//
// 数据来自 model_meta.effort_json（IDE 快照导入或手工填写）。上游原生档位
// （light/high/extra_high…）先归一到网关认的客户端档位（minimal/low/medium/high/xhigh/max），
// 再按模型取并集。未声明的模型不输出该字段——客户端按「不支持档位」处理。
package app

import (
	"encoding/json"
	"strings"
)

// effortCanonical 思考档位原名 → 客户端档位（none/minimal/low/medium/high/xhigh/max）
func effortCanonical(native string) (string, bool) {
	switch strings.ToLower(strings.TrimSpace(native)) {
	case "none":
		return "none", true
	case "minimal":
		return "minimal", true
	case "light", "low", "min":
		return "low", true
	case "medium":
		return "medium", true
	case "high":
		return "high", true
	case "extra_high", "xhigh":
		return "xhigh", true
	case "max", "maximum":
		return "max", true
	}
	return "", false
}

// effortJSONShape model_meta.effort_json 的结构
type effortJSONShape struct {
	Options    []any `json:"options"`
	ByFunction map[string]struct {
		SupportThinking bool  `json:"support_thinking"`
		Options         []any `json:"options"`
	} `json:"by_function"`
	// LearnedAt 这份档位结论是「网关实测学到」的时间（0 = 外部导入/手工填的，永不过期）
	LearnedAt int64 `json:"learned_at,omitempty"`
	// CanDisable 实测「能否关闭思考」；nil = 没测过（区别于测出来是 false）
	CanDisable *bool `json:"can_disable,omitempty"`
	// Unsupported 实测「该模型完全不支持思考」（无档位可发）
	Unsupported bool `json:"thinking_unsupported,omitempty"`
}

// EffortUnion 汇总「模型对外 ID => 客户端档位列表」；只有档位声明的模型才在结果里。
//
// modelToSource 提供 (sid, mid) → 对外 ID 的映射。
func (a *App) EffortUnion(entries []ModelRow) map[string][]string {
	union := map[string][]string{}
	meta := a.ModelMetaAll()
	// 阶段 5：能力表优先，缺表/缺行时回退 model_meta.effort_json。
	capsTable := a.modelCapabilitiesAll()
	for _, row := range entries {
		if row.ID == "auto" {
			continue
		}
		var canon []string
		if cr, ok := capsTable[modelCapKey(row.sid, row.mid)]; ok && len(cr.Efforts) > 0 {
			canon = cr.Efforts
		} else {
			canon = canonEffortsFromMeta(meta[row.sid][row.mid])
		}
		if len(canon) == 0 {
			continue
		}
		// 与已有并集合并（同一对外 ID 跨源时取并集，保持首次出现顺序）
		existing := union[row.ID]
		for _, c := range canon {
			found := false
			for _, e := range existing {
				if e == c {
					found = true
					break
				}
			}
			if !found {
				existing = append(existing, c)
			}
		}
		union[row.ID] = existing
	}
	return union
}

// canonEffortsFromMeta 从 model_meta.effort_json 提取归一档位（旧路径回退）
func canonEffortsFromMeta(m *ModelMeta) []string {
	if m == nil || m.EffortJSON == "" {
		return nil
	}
	var d effortJSONShape
	if err := json.Unmarshal([]byte(m.EffortJSON), &d); err != nil {
		return nil
	}
	native := append([]any{}, d.Options...)
	// by_function 里任一槽位支持思考，就把它的档位并进来（不同槽位支持度可能不同）
	for _, cfg := range d.ByFunction {
		if cfg.SupportThinking && cfg.Options != nil {
			native = append(native, cfg.Options...)
		}
	}
	return canonicalEffortStrings(native)
}
