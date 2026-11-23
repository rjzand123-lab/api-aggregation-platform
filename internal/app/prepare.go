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
	case "low", "medium", "high", "xhigh", "none":
		return
	}
	alias := map[string]string{
		"max": "xhigh", "maximum": "xhigh", "absolute": "xhigh",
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

// PrepareUpstreamRequestEx 带拒绝结果的预处理
//
// 为什么要返回 Reject：思考语义无法满足客户端意图时必须**明确报错**，
// 而不能静默降级（详见 thinking_intent.go 的说明）。调用方拿到非空 Reject
// 应直接以 400 返回给客户端。
func (a *App) PrepareUpstreamRequestEx(body map[string]any, src map[string]any, model string, client *Client) (map[string]any, string) {
	out := copyMap(body)

	// 1) 按源映射模型名
	out["model"] = SourceMapModel(src, model)

	// 2) 通用字段适配（思考 / 输出上限 / 停止词 …）
	//
	// 统一走 field_adapt.go 的流水线：识别语义 → 归一 → 按上游形态渲染。
	// 顺序很关键：必须基于**客户端原始请求体**（body）识别，再改写 out；
	// 若放在各字段归一之后，客户端那些非标准表达已经被前面的逻辑动过，
	// 语义就识别不准了。
	//
	// 反代渠道（workbuddy/trae 等）内部直接原样透传，不做语义改写。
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
	//
	// 必须处理「键存在但值是 null」这种形态：`out["tools"]` 用两值取法拿到的
	// tools 是 nil，早期条件写成 `ok && tools != nil` 就直接跳过了整段，
	// **null 原样透传给上游**。实测后果（AMD 源）：
	//   400 {"issues":[{"code":"invalid_type","expected":"array",
	//        "received":"null","path":["tools"]}]}
	// 很多 SDK 在没有工具时会把字段显式写成 null 而不是省略，所以这不是
	// 边缘情况而是高频路径。统一口径：只要归一后拿不到有效数组，就删掉该键
	// ——「没有工具」的正确表达是字段缺失，不是 null，也不是空数组。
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
	if proto == "workbuddy" || proto == "trae" {
		if v, ok := out["reasoning_effort"]; ok {
			if _, isStr := v.(string); !isStr {
				delete(out, "reasoning_effort")
			}
		}
	} else if intent.IsZero() {
		NormalizeReasoningEffort(out)
	}

	// 5) 输出上限收敛
	CapMaxOutputTokens(out)

	// 6) thinking 注入（两级开关）
	//
	// 「从不发送」（thinking_mode=2）是源级的**能力声明**——管理员明确说
	// 该源不吃 thinking 字段，与客户端意图无关，必须无条件生效。
	//
	// 早期实现把整段都套在 intent.IsZero() 里，于是客户端只要带上 thinking，
	// 这个声明就被整个压掉：请求照发、上游 400，管理员在后台看到的设置
	// 仿佛完全没生效（2026-11-23 AMD 源实测，连续 3 次 400）：
	//
	//	"thinking" is not supported on /v1/chat/completions and was not applied.
	//
	// 「总是发送」与「自动」才只在客户端未表达意图时介入，避免覆盖
	// 上面翻译层已经算好的结果。
	// 「从不发送」清的是**全部**思考类字段而不只是 thinking：客户端可能换用
	// enable_thinking / preserve_thinking / reasoning 等方言表达同一意图，
	// 只删 thinking 会漏掉它们，严格上游照样 400。
	if a.effectiveThinkingMode(src, model) == ThinkingModeOff {
		clearThinkFields(out)
	} else if intent.IsZero() {
		a.applyThinkingMode(out, model, src, client)
	}

	return out, ""
}

// ThinkingMode 取值
const (
	ThinkingModeAuto = 0
	ThinkingModeOn   = 1
	ThinkingModeOff  = 2
)

// applyThinkingMode 按「模型级 → 源级 → 自动」的优先级决定是否注入 thinking
//
// 注意：ThinkingModeOff 不在这里处理。它是源级能力声明，必须无条件生效，
// 由调用方在进入本函数前先判定并清理（见 PrepareUpstreamRequestEx 第 6 步），
// 否则客户端一旦自带 thinking 就会把这个声明压掉。
func (a *App) applyThinkingMode(body map[string]any, model string, src map[string]any, client *Client) {
	mode := a.effectiveThinkingMode(src, model)

	if mode == ThinkingModeOn {
		if _, ok := body["thinking"]; !ok {
			body["thinking"] = map[string]any{"type": "enabled"}
		}
		return
	}

	// 自动（旧规则）：密钥开启 ds_opt 且模型名 deepseek 开头才注入
	dsOpt := 0
	if client != nil {
		dsOpt = intOf(client.Key, "ds_opt")
	}
	if dsOpt != 1 || !strings.HasPrefix(strings.ToLower(model), "deepseek") {
		return
	}
	if _, ok := body["thinking"]; !ok {
		body["thinking"] = map[string]any{"type": "enabled"}
	}
	if _, ok := body["temperature"]; !ok {
		body["temperature"] = 0.1
	}
}

// effectiveThinkingMode 模型级优先，其次源级，都未设置则自动
func (a *App) effectiveThinkingMode(src map[string]any, model string) int {
	// 模型级：model_meta.thinking_mode
	if mm := a.ModelMetaAll()[intOf(src, "id")][model]; mm != nil {
		if mm.ThinkingMode == ThinkingModeOn || mm.ThinkingMode == ThinkingModeOff {
			return mm.ThinkingMode
		}
	}
	// 源级：api_sources.thinking_mode
	switch intOf(src, "thinking_mode") {
	case ThinkingModeOn:
		return ThinkingModeOn
	case ThinkingModeOff:
		return ThinkingModeOff
	}
	return ThinkingModeAuto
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
//
// 与 PHP v1/protocol-convert.php validate_messages 一致：
//   - 空 messages 但有 tools → 自动注入一条 system 消息（工具注册初始化）
//   - 空 messages 且无 tools → 400 invalid_request_error
//
// 返回 (错误信息, 状态码, 错误类型)；空串表示通过。
// 注意：会自动修改 body 的 messages 字段。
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
