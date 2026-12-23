// 各语义的编解码器实现（FieldCodec 的具体实现）
//
// 每个 codec 只做两件事：从客户端请求体认出「这个语义想表达什么」，
// 以及按上游形态写回。清理、记忆、降级决策由 field_adapt.go 的流水线统一处理。
package app

import (
	"strings"
)

// ---------------------------------------------------------------- 思考

// thinkingCodec 思考语义（最复杂的一个：有多种字段、多个取值写法）
//
// 实际归一逻辑复用 thinking_intent.go，这里只做适配层接口的桥接。
type thinkingCodec struct{}

func (thinkingCodec) Semantic() FieldSemantic { return SemThinking }

func (thinkingCodec) Fields() []string { return thinkFields }

func (thinkingCodec) Detect(body map[string]any) (any, bool) {
	intent := ParseClientIntent(body)
	if intent.IsZero() {
		return nil, false
	}
	return intent, true
}

func (thinkingCodec) Render(body map[string]any, value any, form string) bool {
	intent, ok := value.(ThinkingIntent)
	if !ok {
		return false
	}
	f := thinkFieldForm(form)
	if intent.Want == ThinkOff {
		_, ok := renderOff(body, f)
		return ok
	}
	effort := intent.Effort
	if effort == EffortEmpty {
		effort = EffortMedium
	}
	if _, ok = renderOn(body, f, effort, 0); !ok {
		return false
	}
	applyThinkBudget(body, effort, intent.Budget)
	return ok
}

// ---------------------------------------------------------------- 输出上限

// maxTokensCodec 输出上限语义
//
// 客户端可能发三种写法，上游接受的也不同：
//
//	max_tokens            OpenAI 传统写法（最通用）
//	max_completion_tokens 新版写法（部分上游不认）
//	max_output_tokens     Responses API 写法
//
// 归一成「一个整数值」，渲染时按上游形态选字段名。
type maxTokensCodec struct{}

func (maxTokensCodec) Semantic() FieldSemantic { return SemMaxTokens }

func (maxTokensCodec) Fields() []string {
	return []string{"max_tokens", "max_completion_tokens", "max_output_tokens"}
}

func (maxTokensCodec) Detect(body map[string]any) (any, bool) {
	// 优先级：max_tokens > max_completion_tokens > max_output_tokens
	for _, f := range []string{"max_tokens", "max_completion_tokens", "max_output_tokens"} {
		if v, ok := body[f]; ok && v != nil {
			if n, ok := toIntStrict(v); ok && n > 0 {
				return n, true
			}
		}
	}
	return nil, false
}

func (maxTokensCodec) Render(body map[string]any, value any, form string) bool {
	n, ok := value.(int)
	if !ok || n <= 0 {
		return false
	}
	// 上限收敛：所有写法统一走 CapMaxOutputTokens 的常量
	if n > MaxOutputTokensCap {
		n = MaxOutputTokensCap
	}
	field := "max_tokens"
	switch form {
	case "max_completion_tokens":
		field = "max_completion_tokens"
	case "max_output_tokens":
		field = "max_output_tokens"
	}
	body[field] = n
	return true
}

// ---------------------------------------------------------------- 停止词

// stopCodec 停止词语义
//
// 上游差异：有的只收数组（stop: ["a","b"]），有的只收字符串，
// 有的用 stop_sequences（Anthropic 风格命名）。
type stopCodec struct{}

func (stopCodec) Semantic() FieldSemantic { return SemStop }

func (stopCodec) Fields() []string { return []string{"stop", "stop_sequences"} }

func (stopCodec) Detect(body map[string]any) (any, bool) {
	v, ok := body["stop"]
	if !ok || v == nil {
		v, ok = body["stop_sequences"]
		if !ok || v == nil {
			return nil, false
		}
	}
	switch t := v.(type) {
	case string:
		if strings.TrimSpace(t) == "" {
			return nil, false
		}
		return []string{t}, true
	case []any:
		out := make([]string, 0, len(t))
		for _, x := range t {
			if s, ok := x.(string); ok && s != "" {
				out = append(out, s)
			}
		}
		if len(out) == 0 {
			return nil, false
		}
		return out, true
	case []string:
		if len(t) == 0 {
			return nil, false
		}
		return t, true
	}
	return nil, false
}

func (stopCodec) Render(body map[string]any, value any, form string) bool {
	list, ok := value.([]string)
	if !ok || len(list) == 0 {
		return false
	}
	field := "stop"
	asArray := true
	switch form {
	case "stop_sequences":
		field = "stop_sequences"
	case "stop_string":
		asArray = false
	}
	if asArray {
		arr := make([]any, len(list))
		for i, s := range list {
			arr[i] = s
		}
		body[field] = arr
		return true
	}
	body[field] = list[0]
	return true
}
