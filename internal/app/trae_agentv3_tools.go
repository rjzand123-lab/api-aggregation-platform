// Trae agent-v3 工具参数分片合并、run_mcp 解包、结束原因归一与用量归并。
package app

import (
	"encoding/json"
	"math"
	"sort"
	"strconv"
	"strings"
)

// ---- 工具分片合并与用量 ----

// traeA3DecodeFragment 把分片（JSON 串或对象）解成 map；解不出返回 nil
func traeA3DecodeFragment(fragment any) map[string]any {
	if fragment == nil {
		return nil
	}
	if m, ok := fragment.(map[string]any); ok {
		return m
	}
	text, ok := fragment.(string)
	if !ok || strings.TrimSpace(text) == "" {
		return nil
	}
	var obj map[string]any
	if json.Unmarshal([]byte(text), &obj) != nil {
		return nil
	}
	return obj
}

// traeA3MergeToolArguments 按 key 合并分片参数：字符串拼接（前缀去重），
// 非字符串取最后值；无任何对象分片时回退最后一个可解析对象。
//
// 两阶段：① 收集每个 key 的分片序列；② 逐 key 归并。
func traeA3MergeToolArguments(fragments []any) map[string]any {
	keys := []string{}
	fields := map[string][]any{}
	for _, frag := range fragments {
		obj := traeA3DecodeFragment(frag)
		if obj == nil {
			continue
		}
		objKeys := make([]string, 0, len(obj))
		for k := range obj {
			objKeys = append(objKeys, k)
		}
		sort.Strings(objKeys)
		for _, k := range objKeys {
			if _, seen := fields[k]; !seen {
				keys = append(keys, k)
			}
			fields[k] = append(fields[k], obj[k])
		}
	}
	if len(keys) == 0 {
		for i := len(fragments) - 1; i >= 0; i-- {
			if obj := traeA3DecodeFragment(fragments[i]); obj != nil {
				return obj
			}
		}
		return map[string]any{}
	}
	out := make(map[string]any, len(keys))
	for _, k := range keys {
		var text string
		var last any
		hasString, hasOther := false, false
		for _, v := range fields[k] {
			if s, ok := v.(string); ok {
				if s == "" {
					continue
				}
				hasString = true
				if text != "" && strings.HasPrefix(s, text) {
					text = s
				} else {
					text += s
				}
				continue
			}
			hasOther, last = true, v
		}
		switch {
		case hasString:
			out[k] = text
		case hasOther:
			out[k] = last
		}
	}
	return out
}

// traeA3StripClientPrefix 去 client_ 前缀（仅当原名不在白名单、去前缀后在白名单）
func traeA3StripClientPrefix(name string, allowed map[string]bool) string {
	name = strings.TrimSpace(name)
	if allowed[name] {
		return name
	}
	if rest, ok := strings.CutPrefix(name, "client_"); ok && allowed[rest] {
		return rest
	}
	return name
}

// traeA3UnwrapToolCall run_mcp 解包 + client_ 前缀还原
func traeA3UnwrapToolCall(toolName string, args map[string]any, allowed map[string]bool) (string, map[string]any) {
	name := traeA3StripClientPrefix(toolName, allowed)
	if name != "run_mcp" || args == nil {
		return name, args
	}
	innerRaw, _ := traeA3First(args, "tool_name", "name").(string)
	if strings.TrimSpace(innerRaw) == "" {
		return name, args
	}
	innerName := traeA3StripClientPrefix(innerRaw, allowed)
	inner := traeA3First(args, "args", "arguments")
	if text, ok := inner.(string); ok {
		var parsed any
		if json.Unmarshal([]byte(text), &parsed) == nil {
			inner = parsed
		} else {
			inner = map[string]any{"arguments": text}
		}
	}
	innerRec, _ := inner.(map[string]any)
	if innerRec == nil {
		innerRec = map[string]any{}
	}
	return innerName, innerRec
}

// traeA3NumValue 数字或数字字符串
func traeA3NumValue(v any) (float64, bool) {
	switch n := v.(type) {
	case float64:
		if !math.IsNaN(n) && !math.IsInf(n, 0) && n >= 0 {
			return n, true
		}
	case int:
		if n >= 0 {
			return float64(n), true
		}
	case int64:
		if n >= 0 {
			return float64(n), true
		}
	case json.Number:
		if f, err := n.Float64(); err == nil && f >= 0 {
			return f, true
		}
	case string:
		if n != "" {
			digits := true
			for i := 0; i < len(n); i++ {
				if n[i] < '0' || n[i] > '9' {
					digits = false
					break
				}
			}
			if digits {
				if f, err := strconv.ParseFloat(n, 64); err == nil {
					return f, true
				}
			}
		}
	}
	return 0, false
}

// traeA3MergeUsage 合并 token_usage 事件：
//
//	数值字段取各帧最大值（累计快照语义，后帧重置不会把已记录值拉低）；
//	credits/billable 取最后值；明细子对象逐 key 取最大值；
//	缺 total_tokens 时由 prompt+completion 求和兜底。
func traeA3MergeUsage(target map[string]any, data any) {
	record := traeA3DecodeFragment(data)
	if record == nil {
		return
	}
	source := record
	if nested, ok := record["usage"].(map[string]any); ok && nested != nil {
		source = nested
	}
	pick := func(dst map[string]any, key string, v any) {
		if f, ok := traeA3NumValue(v); ok {
			if old, has := dst[key]; !has || f > traeA3Num(old) {
				dst[key] = f
			}
		}
	}
	for _, key := range traeA3UsageKeys {
		if v, ok := source[key]; ok {
			pick(target, key, v)
		}
	}
	for _, alias := range []struct {
		dst  string
		keys []string
	}{
		{"prompt_tokens", []string{"input_tokens", "promptTokens", "inputTokens"}},
		{"completion_tokens", []string{"output_tokens", "completionTokens", "outputTokens"}},
		{"reasoning_tokens", []string{"reasoningTokens"}},
		{"cache_read_input_tokens", []string{"cacheReadInputTokens", "cacheReadTokens"}},
		{"cache_creation_input_tokens", []string{"cacheWriteInputTokens", "cacheWriteTokens"}},
	} {
		if _, has := target[alias.dst]; has {
			continue
		}
		for _, k := range alias.keys {
			if v, ok := source[k]; ok {
				pick(target, alias.dst, v)
			}
		}
	}
	for _, key := range []string{"credits", "credit", "original_credits"} {
		if v, ok := source[key]; ok && v != nil {
			target[key] = v
		}
	}
	if v, ok := source["billable"]; ok && v != nil {
		switch b := v.(type) {
		case bool:
			target["billable"] = b
		default:
			if n, ok := traeA3NumValue(v); ok {
				target["billable"] = n != 0
			}
		}
	}
	for _, key := range traeA3UsageDetailsKeys {
		details, ok := source[key].(map[string]any)
		if !ok || details == nil {
			continue
		}
		merged, _ := target[key].(map[string]any)
		if merged == nil {
			merged = map[string]any{}
		}
		for k, v := range details {
			pick(merged, k, v)
		}
		target[key] = merged
	}
	// 缓存命中不超过输入总量（上游偶发把缓存命中报得比 prompt 还大）
	if prompt, ok := traeA3NumValue(target["prompt_tokens"]); ok {
		for _, key := range []string{"cache_read_input_tokens", "cached_tokens", "prompt_cache_hit_tokens"} {
			if v, ok := traeA3NumValue(target[key]); ok && v > prompt {
				target[key] = prompt
			}
		}
	}
	if _, has := target["total_tokens"]; !has {
		p := traeA3Num(target["prompt_tokens"])
		c := traeA3Num(target["completion_tokens"])
		if p > 0 || c > 0 {
			target["total_tokens"] = p + c
		}
	}
}

// traeA3Num 宽松取数值（非数值归零）
func traeA3Num(v any) float64 {
	if f, ok := traeA3NumValue(v); ok {
		return f
	}
	return 0
}

// traeA3MapFinishReason 上游结束原因归一
func traeA3MapFinishReason(reason string) string {
	v := strings.ToLower(strings.TrimSpace(traeA3Str(reason)))
	if m, ok := traeA3FinishReasonAlias[v]; ok {
		return m
	}
	for _, known := range []string{"stop", "length", "tool_calls", "content_filter"} {
		if v == known {
			return v
		}
	}
	return "stop"
}

// traeA3FinishReasonAlias 上游原生结束原因 → OpenAI 结束原因
var traeA3FinishReasonAlias = map[string]string{
	"end_turn":   "stop",
	"tool_use":   "tool_calls",
	"max_tokens": "length",
}

// traeA3UsageKeys 用量数值字段（协议字段名，供归并时取最大值）
var traeA3UsageKeys = []string{
	"prompt_cache_miss_tokens", "prompt_cache_hit_tokens", "cached_tokens",
	"cache_read_input_tokens", "cache_creation_input_tokens", "reasoning_tokens",
	"total_tokens", "completion_tokens", "prompt_tokens",
}

// traeA3UsageDetailsKeys 明细子对象字段，内部按 key 取最大值
var traeA3UsageDetailsKeys = []string{"prompt_tokens_details", "completion_tokens_details"}
