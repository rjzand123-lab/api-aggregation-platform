// 请求预处理：tools 归一化、reasoning_effort 归一化、输出上限收敛、thinking 注入。
//
// 对齐 PHP v1/request-prep.php 与 common/proxy.php normalize_tools()。
// 这里的每一条约束都来自线上故障：
//   - tools 有两种客户端格式（标准数组 / 字典），必须统一成 OpenAI 标准数组
//   - parameters 的 `{}` 经 JSON 往返会变 `[]`，严格校验的上游会 400
//   - reasoning_effort 对反代渠道必须原样透传（通用归一化会把 max→xhigh、删掉 light）
//   - 三种 max_tokens 写法都要收敛（客户端用哪个字段不由网关决定）
package app

import (
	"encoding/json"
	"strings"
)

// schemaArrayKeys JSON Schema 里明确是数组的字段（其余位置的空数组应还原为空对象）
var schemaArrayKeys = map[string]bool{
	"required": true, "enum": true, "allOf": true,
	"anyOf": true, "oneOf": true, "prefixItems": true,
}

// emptyObject 序列化为 `{}` 的哨兵类型。
// Go 的 map[string]any{} 会序列化成 `{}`，可直接使用；
// 这里单独定义是为了让「空 schema」语义在代码里显式可见。
type emptyObject = map[string]any

// ToolParametersFix 规整单个 tool 的 function.parameters。
//
// 两个必须修的场景（PHP 把 JSON 的 `{}` 解成 `[]` 造成的）：
//  1. 客户端发 "parameters": {} → 变 []，严格校验的上游报
//     "invalid 'parameters' schema: [] is not of type 'object'"
//  2. 客户端压根没给 parameters → 上游同样拒（缺 schema）
//
// 两者都归一为空 schema 对象 {}（JSON Schema 里等价于「接受任意参数」）。
func ToolParametersFix(p any) any {
	// 少数客户端把 schema 序列化成字符串传过来：能解就解，避免整段丢掉
	if s, ok := p.(string); ok {
		var decoded any
		if json.Unmarshal([]byte(strings.TrimSpace(s)), &decoded) == nil {
			p = decoded
		} else {
			p = nil
		}
	}
	m, ok := p.(map[string]any)
	if !ok || len(m) == 0 {
		return emptyObject{}
	}
	return fixSchemaTypes(m)
}

// fixSchemaTypes 递归修复 {} → [] 的丢失
func fixSchemaTypes(schema map[string]any) any {
	if len(schema) == 0 {
		return emptyObject{}
	}
	out := make(map[string]any, len(schema))
	for k, v := range schema {
		switch val := v.(type) {
		case map[string]any:
			if len(val) == 0 && !schemaArrayKeys[k] {
				out[k] = emptyObject{} // 原本是空对象
			} else {
				out[k] = fixSchemaTypes(val)
			}
		case []any:
			if len(val) == 0 {
				if schemaArrayKeys[k] {
					out[k] = []any{}
				} else {
					out[k] = emptyObject{}
				}
				continue
			}
			items := make([]any, 0, len(val))
			for _, item := range val {
				if im, ok := item.(map[string]any); ok {
					if len(im) == 0 {
						items = append(items, emptyObject{})
					} else {
						items = append(items, fixSchemaTypes(im))
					}
					continue
				}
				items = append(items, item)
			}
			out[k] = items
		default:
			out[k] = v
		}
	}
	return out
}

// NormalizeTools 把 tools 归一化为 OpenAI 标准函数调用数组。
//
// 客户端会发三种形态：
//   - 标准数组 [{type:function, function:{name,description,parameters}}]
//   - 平铺格式 [{type:function, name, parameters}]（部分上游/客户端）
//   - 字典格式 {name: {description, inputSchema: {jsonSchema}}}
//
// 返回 nil 表示没有可用 tools，调用方应把该字段删掉。
func NormalizeTools(tools any) []any {
	if tools == nil {
		return nil
	}
	list, ok := tools.([]any)
	if ok {
		if len(list) == 0 {
			return nil
		}
		return normalizeToolsList(list)
	}
	if dict, ok := tools.(map[string]any); ok {
		if len(dict) == 0 {
			return nil
		}
		return normalizeToolsDict(dict)
	}
	return nil
}

// normalizeToolsList 归一化数组格式
func normalizeToolsList(list []any) []any {
	out := make([]any, 0, len(list))
	for _, item := range list {
		t, ok := item.(map[string]any)
		if !ok {
			continue
		}
		if fnRaw, ok := t["function"]; ok {
			fn, ok := fnRaw.(map[string]any)
			if !ok {
				continue
			}
			// 无论有没有传、是不是空对象，都归一成合法 schema
			fn["parameters"] = ToolParametersFix(fn["parameters"])
			out = append(out, map[string]any{"type": "function", "function": fn})
			continue
		}
		// 平铺格式
		if name, ok := t["name"]; ok && name != nil {
			if _, hasParams := t["parameters"]; hasParams {
				out = append(out, map[string]any{
					"type": "function",
					"function": map[string]any{
						"name":        toStr(name),
						"description": toStr(t["description"]),
						"parameters":  ToolParametersFix(t["parameters"]),
					},
				})
			}
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}
