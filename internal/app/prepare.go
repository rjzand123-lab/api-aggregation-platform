// 请求预处理：tools 归一化、reasoning_effort 归一化、输出上限收敛、thinking 注入。
// 详细决策记录已移入知识库与提交说明。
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
// 详细决策记录已移入知识库与提交说明。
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
// 详细决策记录已移入知识库与提交说明。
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

// ---- 合并自 prepare_part2.go ----

// 本文件由 prepare.go 按职责拆分而来（原文件超 200 行硬上限）。

// normalizeToolsDict 归一化字典格式 {name: {description, inputSchema:{jsonSchema}}}
func normalizeToolsDict(dict map[string]any) []any {
	out := make([]any, 0, len(dict))
	for name, defRaw := range dict {
		def, ok := defRaw.(map[string]any)
		if !ok {
			continue
		}
		var params any
		if in, ok := def["inputSchema"].(map[string]any); ok {
			if js, ok := in["jsonSchema"]; ok {
				if jm, ok := js.(map[string]any); ok {
					if _, hasType := jm["type"]; hasType {
						params = ToolParametersFix(jm)
					}
				}
			}
		}
		if params == nil {
			params = emptyObject{"type": "object", "properties": emptyObject{}}
		}
		out = append(out, map[string]any{
			"type": "function",
			"function": map[string]any{
				"name":        name,
				"description": toStr(def["description"]),
				"parameters":  params,
			},
		})
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// NormalizeReasoningEffort 通用 reasoning_effort 归一化
//
// 只对非反代渠道调用：反代渠道（workbuddy/trae）必须原样透传，
// 否则「档位实测」测出的值在真实请求里传不过去。
func NormalizeReasoningEffort(body map[string]any) {
	raw, ok := body["reasoning_effort"]
	if !ok {
		return
	}
	s, ok := raw.(string)
	if !ok {
		return // 非字符串：PHP 也原样保留（不是 string 就 return body）
	}
	e := strings.ToLower(strings.TrimSpace(s))
	switch e {
	case "minimal", "low", "medium", "high", "xhigh", "max", "none":
		return
	}
	alias := map[string]string{
		"maximum": "max", "absolute": "max", "highest": "max",
		"min": "low", "minimum": "low", "off": "none",
	}
	if v, ok := alias[e]; ok {
		body["reasoning_effort"] = v
		return
	}
	delete(body, "reasoning_effort")
}

// MaxOutputTokensCap 最大输出 token 上限（超出截断）
const MaxOutputTokensCap = 65536

// CapMaxOutputTokens 三种 max_tokens 写法一并收敛。
// 历史实现只截断 max_tokens，而不少客户端发 max_completion_tokens，被原样透传后上游 400。
func CapMaxOutputTokens(body map[string]any) {
	for _, field := range []string{"max_tokens", "max_completion_tokens", "max_output_tokens"} {
		v, ok := body[field]
		if !ok || v == nil {
			continue
		}
		if n, ok := toIntStrict(v); ok && n > MaxOutputTokensCap {
			body[field] = MaxOutputTokensCap
		}
	}
}

// PrepareUpstreamRequest 请求预处理总入口
//
// src 用于取协议与 thinking 模式；client 用于取密钥级开关。
func (a *App) PrepareUpstreamRequest(body map[string]any, src map[string]any, model string, client *Client) map[string]any {
	out, _ := a.PrepareUpstreamRequestEx(body, src, model, client)
	return out
}

// ---- 合并自 prepare_part3.go ----

// 发上游前的一次性整形流水线：模型名 → 字段适配 → tools → 档位 → 上限 → 思考注入。
// 思考开关的判定与注入在 prepare_thinking.go（备源路径单独复用它）。

// PrepareUpstreamRequestEx 带拒绝结果的预处理
//
// 为什么要返回 Reject：思考语义无法满足客户端意图时必须**明确报错**，
// 而不能静默降级（详见 thinking_intent.go 的说明）。调用方拿到非空 Reject
// 应直接以 400 返回给客户端。
func (a *App) PrepareUpstreamRequestEx(body map[string]any, src map[string]any, model string, client *Client) (map[string]any, string) {
	out := copyMap(body)

	// 1) 按源映射模型名
	out["model"] = a.UpstreamModelFor(src, model)

	// 2) 通用字段适配（思考 / 输出上限 / 停止词 …）
	// 必须基于**客户端原始请求体**识别再改写 out：放在归一之后语义就识别不准了。
	// 反代渠道在 field_adapt.go 里整体透传，不做语义改写。
	adapt := a.AdaptFields(out, AdaptContext{
		App:      a,
		Source:   src,
		SourceID: intOf(src, "id"),
		Model:    model,
		Proto:    strOf(src, "protocol"),
		// 密钥级兼容策略：上游不支持某字段时转换/舍弃/报错，
		// 由管理员在后台密钥里配置（client_keys.compat_json）。
		Compat: ParseKeyCompat(keyOf(client)),
	})
	if adapt.Reject != "" {
		// 把「去哪改」的引导一并带回给客户端，避免只报错不给路径
		return out, adapt.Reject + "。" + adapt.RejectHint
	}
	out = adapt.Body
	intent := ParseClientIntent(body)

	// 3) tools 归一化
	// 必须处理「键存在但值是 null」：SDK 无工具时常显式写 null，原样透传会 400
	// （AMD 源实测 invalid_type）。没有工具的正确表达是字段缺失，不是 null。
	if tools, ok := out["tools"]; ok {
		if norm := NormalizeTools(tools); norm == nil {
			delete(out, "tools")
		} else {
			out["tools"] = norm
		}
	}

	// 4) reasoning_effort 兜底归一（上面的翻译层已处理带意图的场景；
	//    这里只兜「客户端没表达意图、但带了非法值」的残余情况）
	proto := strings.ToLower(strings.TrimSpace(strOf(src, "protocol")))

	// 反代渠道：落地思考意图 → 按实测集合归一取值 → 去掉互斥字段。
	// 三件事在 relay_think_tier.go 的 applyRelayThinking 里一次做完，
	// 备源路径（attempt_build.go）调同一个函数，不再各写一遍。
	compat := ParseKeyCompat(keyOf(client))
	if relayProtoPassthrough(proto) {
		out = a.applyRelayThinking(out, src, model, intent, compat)
	} else if intent.IsZero() {
		NormalizeReasoningEffort(out)
	}
	// 把思考兼容策略带给 400 修复链：原样透传模式不许替调用方换算档位。
	SetThinkPolicy(out, compat.PolicyFor(SemThinking))

	// 5) 输出上限收敛
	CapMaxOutputTokens(out)

	// 6) thinking 注入（两级开关）
	a.applyThinkingGate(out, src, model, intent, keyOf(client))

	// 7) 按渠道改写 system/developer 里的客户端身份句（默认全部反代渠道开启）
	a.applyPromptUnflag(out, src)

	return out, ""
}

func toStr(v any) string {
	if v == nil {
		return ""
	}
	if s, ok := v.(string); ok {
		return s
	}
	return ""
}

// ---- 合并自 prepare_part4.go ----

// 本文件由 prepare.go 按职责拆分而来（原文件超 200 行硬上限）。

// toIntStrict 严格整型（只接受数值类型，字符串数字也接受，与 PHP 的 (int) 行为一致）
func toIntStrict(v any) (int, bool) {
	switch x := v.(type) {
	case int:
		return x, true
	case int64:
		return int(x), true
	case float64:
		return int(x), true
	case string:
		n := atoiSafe(x)
		return n, true
	}
	return 0, false
}

// ValidateMessages 校验消息数组
// 详细决策记录已移入知识库与提交说明。
func ValidateMessages(body map[string]any) (string, int, string) {
	msgs, _ := body["messages"].([]any)
	if len(msgs) > 0 {
		return "", 0, ""
	}
	if tools, ok := body["tools"]; ok && tools != nil {
		if arr, ok := tools.([]any); ok && len(arr) > 0 {
			body["messages"] = []any{map[string]any{
				"role": "system", "content": "工具注册初始化",
			}}
			return "", 0, ""
		}
		// tools 是字典形态也算「有 tools」
		if m, ok := tools.(map[string]any); ok && len(m) > 0 {
			body["messages"] = []any{map[string]any{
				"role": "system", "content": "工具注册初始化",
			}}
			return "", 0, ""
		}
	}
	return "请求必须包含至少一条消息", 400, "invalid_request_error"
}

// EffectiveThinkingMode 导出版本：供 httpsrv 写参数档案用
func (a *App) EffectiveThinkingMode(src map[string]any, model string) int {
	return a.effectiveThinkingMode(src, model)
}
