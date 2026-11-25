// 本文件由 sqlite.go 按职责拆分而来（原文件超 200 行硬上限）。
package app

import (
	"bytes"
)

// TraeVscdbModelMap 从 state.vscdb 提取 model_list_map 的原始 JSON
//
// 对齐 PHP：查 ItemTable 表，key 匹配 AI.agent.model.model_list_map，
// 同一账号可能并存多份（不同窗口/版本写入），需要全部返回供合并。
func TraeVscdbModelMap(data []byte) ([]string, error) {
	db, err := openSQLite(data)
	if err != nil {
		return nil, err
	}
	// schema 从第 1 页读（sqlite_master），找 ItemTable 的 rootpage
	itemRoot := 0
	if err := db.walkTable(1, 1, func(row sqliteRow) bool {
		// sqlite_master: type, name, tbl_name, rootpage, sql
		if len(row) < 4 {
			return true
		}
		if row[0].String() == "table" && row[1].String() == "ItemTable" {
			itemRoot = int(row[3].Int)
			return false
		}
		return true
	}); err != nil {
		return nil, err
	}
	if itemRoot == 0 {
		return nil, errSQLite // 没有 ItemTable（不是 VS Code 的 state.vscdb）
	}

	var out []string
	if err := db.walkTable(itemRoot, 1, func(row sqliteRow) bool {
		if len(row) < 2 {
			return true
		}
		key := row[0].String()
		if !bytes.Contains([]byte(key), []byte("AI.agent.model.model_list_map")) {
			return true
		}
		val := row[1].String()
		if bytes.TrimSpace([]byte(val)) == nil {
			return true
		}
		out = append(out, val)
		return true
	}); err != nil {
		return nil, err
	}
	if len(out) == 0 {
		return nil, errSQLite
	}
	return out, nil
}

// TraeModelParseResult 模型目录解析结果
type TraeModelParseResult struct {
	OK      bool
	Error   string
	Models  []map[string]any
	Product string
}

// TraeParseModelMap 解析 model_list_map JSON（对应 PHP trae_parse_model_map）
//
// 同一账号可能并存多份；新版把档位放 reasoning_effort_options（常为 null），
// 老版放 reasoning_effort_config（有数据）。只取一份会拿到空壳，
// 因此逐份解析后按「分组 + 模型名」合并，同模型保留档位信息最全的那条。
func TraeParseModelMap(jsonDocs []string, _ []string) TraeModelParseResult {
	type entry struct {
		group string
		name  string
		data  map[string]any
		rank  int
	}
	merged := make(map[string]map[string]*entry)
	order := make([]string, 0, 8)
	product := ""

	for _, doc := range jsonDocs {
		var m map[string]any
		if sqliteJSONUnmarshal(doc, &m) != nil {
			continue
		}
		if p := strOf(m, "product"); p != "" && product == "" {
			product = p
		}
		for g, list := range m {
			arr, ok := list.([]any)
			if !ok {
				continue
			}
			if merged[g] == nil {
				merged[g] = make(map[string]*entry)
				order = append(order, g)
			}
			for _, item := range arr {
				e, ok := item.(map[string]any)
				if !ok {
					continue
				}
				name := stringsTrim(strOf(e, "name"))
				if name == "" {
					continue
				}
				rank := effortRank(e)
				if cur, exists := merged[g][name]; !exists || rank > cur.rank {
					merged[g][name] = &entry{group: g, name: name, data: e, rank: rank}
				}
			}
		}
	}

	out := make([]map[string]any, 0, 64)
	for _, g := range order {
		for _, name := range sortedKeys(merged[g]) {
			e := merged[g][name]
			item := map[string]any{
				"id":      e.name,
				"name":    e.name,
				"group":   g,
				"product": product,
			}
			if v, ok := e.data["reasoning"]; ok && v != nil {
				item["reasoning"] = v
			}
			if v, ok := e.data["reasoning_effort_options"]; ok && v != nil {
				item["reasoning_effort_options"] = v
			}
			if v, ok := e.data["reasoning_effort_config"]; ok && v != nil {
				item["reasoning_effort_config"] = v
			}
			if v, ok := e.data["display_name"]; ok {
				item["display_name"] = v
			}
			out = append(out, item)
		}
	}
	if len(out) == 0 {
		return TraeModelParseResult{Error: "解析结果为空：model_list_map 里没有可用模型"}
	}
	return TraeModelParseResult{OK: true, Models: out, Product: product}
}

// effortRank 档位信息丰富度评分（用于多份合并时择优）
func effortRank(e map[string]any) int {
	rank := 0
	for _, k := range []string{"reasoning_effort_options", "reasoning_effort_config"} {
		v, ok := e[k]
		if !ok || v == nil {
			continue
		}
		switch t := v.(type) {
		case []any:
			rank += len(t) * 2
		case map[string]any:
			rank += len(t) * 2
		default:
			rank++
		}
	}
	if v, ok := e["reasoning"]; ok && v != nil {
		rank++
	}
	return rank
}
