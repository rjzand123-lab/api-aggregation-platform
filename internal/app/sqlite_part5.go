// 本文件由 sqlite.go 按职责拆分而来（原文件超 200 行硬上限）。
package app

import (
	"encoding/json"
	"sort"
	"strings"
)

// TraeParseModelsSnapshot 解析 models.json（对应 PHP trae_parse_models_snapshot）
func TraeParseModelsSnapshot(raw string) TraeModelParseResult {
	var doc map[string]any
	if sqliteJSONUnmarshal(raw, &doc) != nil {
		return TraeModelParseResult{Error: "不是合法的 JSON：请上传 models.json 或 state.vscdb"}
	}
	// 可以是 {models:[...]} 或直接 [...]（包在 map 里时取 models 或 model_list_map）
	if arr, ok := doc["models"].([]any); ok {
		out := make([]map[string]any, 0, len(arr))
		for _, item := range arr {
			if m, ok := item.(map[string]any); ok {
				out = append(out, m)
			}
		}
		if len(out) == 0 {
			return TraeModelParseResult{Error: "models 数组为空"}
		}
		return TraeModelParseResult{OK: true, Models: out, Product: strOf(doc, "product")}
	}
	// 退化为 model_list_map 形式
	if _, ok := doc["model_list_map"]; ok {
		b, _ := sqliteJSONMarshal(doc["model_list_map"])
		return TraeParseModelMap([]string{string(b)}, nil)
	}
	return TraeModelParseResult{Error: "无法识别的 models.json 结构（需要 models 数组或 model_list_map）"}
}

// ---------------------------------------------------------------- 本地工具

// sqliteJSONUnmarshal 解析 JSON 字符串（避免与测试辅助同名）
func sqliteJSONUnmarshal(s string, v any) error {
	return json.Unmarshal([]byte(s), v)
}

// sqliteJSONMarshal 序列化 JSON（避免与测试辅助同名）
func sqliteJSONMarshal(v any) ([]byte, error) {
	return json.Marshal(v)
}

// stringsTrim 去首尾空白
func stringsTrim(s string) string {
	return strings.TrimSpace(s)
}

// sortedKeys 取 map 的键并按字典序返回（保证输出顺序稳定，便于比对）
func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}
