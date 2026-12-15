// 本文件由 workbuddy_probe.go 按职责拆分而来（原文件超 200 行硬上限）。
package app

import (
	"strings"
)

// extractModelItems 从 /v3/config 里提取结构化模型列表（去重保序）
//
// 优先读顶层 data.models（实测最权威、带 credits）；找不到时退回递归扫描，
// 兼容不同版本把目录放在别处的情况。
func extractModelItems(root map[string]any) []WorkBuddyModelItem {
	out := make([]WorkBuddyModelItem, 0, 32)
	seen := map[string]bool{}

	add := func(m map[string]any) {
		id := strings.TrimSpace(strOf(m, "id"))
		if id == "" || seen[id] {
			return
		}
		seen[id] = true
		out = append(out, WorkBuddyModelItem{
			ID:         id,
			Name:       strings.TrimSpace(strOf(m, "name")),
			Multiplier: workbuddyParseCredits(strOf(m, "credits")),
			Vision:     boolOf(m, "supportsImages"),
			// 长度信息：优先 contextWindow.defaultLength，退回 maxInputTokens。
			// 用 defaultLength 而不是上限 960000——默认值是产品实际用的窗口，
			// 上限是理论可配的最大值，按上限填会让预算算得过于乐观。
			ContextWindow:   workbuddyContextLen(m),
			MaxInputTokens:  intOf(m, "maxInputTokens"),
			MaxOutputTokens: intOf(m, "maxOutputTokens"),
			Tools:           boolOf(m, "supportsToolCall"),
			Reasoning:       boolOf(m, "supportsReasoning"),
		})
	}

	// 首选：data.models（或根上的 models）
	for _, holder := range []map[string]any{root, mapOfAny(root["data"])} {
		if holder == nil {
			continue
		}
		if arr, ok := holder["models"].([]any); ok {
			for _, it := range arr {
				if m, ok := it.(map[string]any); ok {
					add(m)
				}
			}
			if len(out) > 0 {
				return out
			}
		}
	}

	// 兜底：递归扫描（只收带 id 的对象）
	var walk func(v any, depth int)
	walk = func(v any, depth int) {
		if depth > 6 || v == nil {
			return
		}
		switch x := v.(type) {
		case []any:
			for _, item := range x {
				if m, ok := item.(map[string]any); ok && strings.TrimSpace(strOf(m, "id")) != "" {
					add(m)
					continue
				}
				walk(item, depth+1)
			}
		case map[string]any:
			for _, val := range x {
				walk(val, depth+1)
			}
		}
	}
	walk(root, 0)
	return out
}

// WorkBuddyCreditsResult 积分查询结果
type WorkBuddyCreditsResult struct {
	OK            bool
	Total         float64
	CreditTotal   float64
	ResourceTotal float64
	Accounts      []map[string]any
	Message       string
	Error         string
}
