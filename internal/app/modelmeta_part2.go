// 本文件由 modelmeta.go 按职责拆分而来（原文件超 200 行硬上限）。
package app

import (
	"encoding/json"
	"time"
)

// ModelCatalogAll 目录全量（含 status，供 auto 选模型时排除隐藏模型）
func (a *App) ModelCatalogAll() map[string]map[string]any {
	if v, ok := a.l1.get("model_catalog_all"); ok {
		if m, ok := v.(map[string]map[string]any); ok {
			return m
		}
	}
	out := map[string]map[string]any{}
	rows, err := a.DB.Query("SELECT * FROM model_catalog")
	if err == nil {
		for _, r := range rows {
			out[strOf(r, "model_name")] = r
		}
	}
	a.l1.set("model_catalog_all", out, 5*time.Second)
	return out
}

func toFloat(v any) (float64, bool) {
	switch x := v.(type) {
	case float64:
		return x, true
	case int64:
		return float64(x), true
	case string:
		var f float64
		if err := json.Unmarshal([]byte(x), &f); err == nil {
			return f, true
		}
	}
	return 0, false
}

// clampInt 夹紧到 [lo, hi]
func clampInt(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

// boolToInt 任意真值 → 0/1
func boolToInt(v any) int {
	switch x := v.(type) {
	case bool:
		if x {
			return 1
		}
	case float64:
		if x != 0 {
			return 1
		}
	case int64:
		if x != 0 {
			return 1
		}
	case string:
		if x == "1" || x == "true" {
			return 1
		}
	}
	return 0
}
