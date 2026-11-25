// 本文件由 abilities.go 按职责拆分而来（原文件超 200 行硬上限）。
package app

import (
	"encoding/json"
	"strings"
)

// AbilitiesExpandModels 展开一个源的模型列表
//
// 处理三种写法：
//   - JSON 数组（就是 api_sources.models 的实际存储格式）
//   - 逗号/换行分隔的模型名列表（历史数据与手工填写）
//   - "*" 透传源：展开成目录里全部模型
//   - 空列表：无模型
//
// 返回去重后的模型名（保持原顺序，便于调试时对照配置）。
//
// 关键修复（2026-11-22）：早期实现**只**按逗号/空白切分，而 models 列实际存的是
// JSON 数组文本 `["a","b"]`。于是切出来的片段带着方括号和引号，
// 索引里会写进 `["deepseek-v4.1-flash-1017"]` 这种根本不是模型名的脏值——
// 真正的模型名反而进不了索引，开着 route_use_abilities 时表现为
// 「明明配了这个模型却一直 503」。现在优先按 JSON 解析，解析失败才退回切分。
func AbilitiesExpandModels(models string, catalog map[string]bool) []string {
	seen := map[string]bool{}
	out := make([]string, 0, 8)

	appendModel := func(m string) {
		if m == "" || seen[m] {
			return
		}
		seen[m] = true
		out = append(out, m)
	}

	// ① 先按 JSON 数组解析（models 列的规范格式）
	var list []string
	trimmed := strings.TrimSpace(models)
	if strings.HasPrefix(trimmed, "[") {
		var parsed []string
		if err := json.Unmarshal([]byte(trimmed), &parsed); err == nil {
			list = parsed
		}
	}
	// ② 不是 JSON 才退回「逗号/换行/空白分隔」
	if list == nil {
		list = strings.FieldsFunc(models, func(r rune) bool {
			return r == ',' || r == '\n' || r == '\r' || r == ' ' || r == '\t'
		})
	}

	for _, part := range list {
		m := strings.TrimSpace(part)
		if m == "" {
			continue
		}
		if m == "*" {
			// 透传源：目录里所有模型都可用
			for name := range catalog {
				appendModel(name)
			}
			continue
		}
		appendModel(m)
	}
	return out
}

// SelectorAbilityIDs 某模型的 abilities 候选渠道 id 集合
//
// 返回 (id集合, 是否有索引数据)。第二个返回值用来区分
// 「索引里没有该模型」与「索引本身为空」——调用方据此决定是否回退线性扫描。
func (a *App) SelectorAbilityIDs(model string) (map[int]bool, bool) {
	rows := a.AbilitiesLookup(model)
	if len(rows) == 0 {
		return nil, false
	}
	ids := make(map[int]bool, len(rows))
	for _, r := range rows {
		cid := intOf(r, "channel_id")
		if cid > 0 && intOf(r, "enabled") == 1 {
			ids[cid] = true
		}
	}
	if len(ids) == 0 {
		return nil, false
	}
	return ids, true
}
