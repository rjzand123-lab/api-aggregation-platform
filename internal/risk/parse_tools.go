// 工具定义、工具参数和文件内容的独立解析，避免只扫描 messages[].content。
package risk

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"strings"
)

func parseToolCalls(r *Request, raw any, path string) {
	calls, ok := raw.([]any)
	if !ok {
		r.Issues = append(r.Issues, Issue{Path: path, Kind: "invalid_tool_calls", Reason: "tool_calls 不是数组"})
		return
	}
	for i, call := range calls {
		parseToolCall(r, call, fmt.Sprintf("%s[%d]", path, i))
	}
}

func parseToolCall(r *Request, raw any, path string) {
	call, ok := raw.(map[string]any)
	if !ok {
		r.Issues = append(r.Issues, Issue{Path: path, Kind: "invalid_tool_call", Reason: "工具调用不是对象"})
		return
	}
	ctx := parseCtx{path: path, role: "assistant", source: SourceToolCall, message: -1}
	if fn, ok := call["function"].(map[string]any); ok {
		if args, exists := fn["arguments"]; exists {
			parseToolArgument(r, args, childCtx(ctx, ".function.arguments"))
		}
		if name, _ := fn["name"].(string); name != "" {
			addText(r, childCtx(ctx, ".function.name"), "tool_name", name)
		}
		return
	}
	for _, key := range []string{"arguments", "input"} {
		if value, exists := call[key]; exists {
			parseToolArgument(r, value, childCtx(ctx, "."+key))
		}
	}
}

func parseToolArgument(r *Request, value any, ctx parseCtx) {
	switch v := value.(type) {
	case string:
		trimmed := strings.TrimSpace(v)
		if strings.HasPrefix(trimmed, "{") || strings.HasPrefix(trimmed, "[") {
			var decoded any
			if err := json.Unmarshal([]byte(v), &decoded); err == nil {
				parseJSONStrings(r, decoded, ctx, 0)
				return
			}
		}
		// 非法 JSON 字符串仍作为文本检测；协议校验会另行拒绝它。
		addText(r, ctx, "tool_arguments", v)
	default:
		parseJSONStrings(r, v, ctx, 0)
	}
}

func parseTools(r *Request, raw any, field string) {
	if raw == nil {
		return
	}
	tools, ok := raw.([]any)
	if !ok {
		r.Issues = append(r.Issues, Issue{Path: "$." + field, Kind: "invalid_tools", Reason: field + " 不是数组"})
		return
	}
	for i, item := range tools {
		path := fmt.Sprintf("$.%s[%d]", field, i)
		tool, ok := item.(map[string]any)
		if !ok {
			r.Issues = append(r.Issues, Issue{Path: path, Kind: "invalid_tool", Reason: "工具定义不是对象"})
			continue
		}
		fn := tool
		if nested, ok := tool["function"].(map[string]any); ok {
			fn = nested
			path += ".function"
		}
		ctx := parseCtx{path: path, role: "tool", source: SourceToolDefinition, message: -1}
		for _, key := range []string{"description", "instructions"} {
			if text, ok := fn[key].(string); ok {
				addText(r, childCtx(ctx, "."+key), "tool_description", text)
			}
		}
		if params, ok := fn["parameters"]; ok {
			parseJSONStrings(r, params, childCtx(ctx, ".parameters"), 0)
		}
	}
}

// parseJSONStrings 提取参数/schema 中的字符串值，不把 JSON 标点当用户内容。
// 深度限制只用于防御病态对象；超限显式记 Issue，不静默跳过。
func parseJSONStrings(r *Request, value any, ctx parseCtx, depth int) {
	if depth > 64 {
		r.Issues = append(r.Issues, Issue{Path: ctx.path, Kind: "json_too_deep", Reason: "结构化输入嵌套超过 64 层"})
		return
	}
	switch v := value.(type) {
	case string:
		addText(r, ctx, "json_string", v)
	case []any:
		for i, item := range v {
			parseJSONStrings(r, item, childCtx(ctx, fmt.Sprintf("[%d]", i)), depth+1)
		}
	case map[string]any:
		for key, item := range v {
			// 字段名属于协议结构，不作为内容；只扫描值。
			parseJSONStrings(r, item, childCtx(ctx, "."+key), depth+1)
		}
	}
}

func parseFile(r *Request, block map[string]any, ctx parseCtx) {
	ctx.source = SourceFile
	name, _ := block["filename"].(string)
	if name != "" {
		addText(r, childCtx(ctx, ".filename"), "filename", name)
	}
	for _, key := range []string{"text", "content", "file_text"} {
		if text, ok := block[key].(string); ok {
			addText(r, childCtx(ctx, "."+key), "file_text", text)
			return
		}
	}
	if data, ok := block["file_data"].(string); ok && data != "" {
		if text, ok := decodeTextDataURI(data); ok {
			addText(r, childCtx(ctx, ".file_data"), "file_text", text)
			return
		}
		unsupported(r, ctx, "binary_file", "文件是二进制或非文本 data URI")
		return
	}
	if id, _ := block["file_id"].(string); id != "" {
		unsupported(r, ctx, "remote_file", "file_id 内容未下载，不能声称已检测")
		return
	}
	unsupported(r, ctx, "empty_file", "文件块没有可检测的文本内容")
}

func decodeTextDataURI(raw string) (string, bool) {
	if !strings.HasPrefix(raw, "data:") {
		return "", false
	}
	comma := strings.IndexByte(raw, ',')
	if comma < 0 {
		return "", false
	}
	meta := raw[5:comma]
	if !strings.Contains(meta, "text/") && !strings.Contains(meta, "json") && !strings.Contains(meta, "xml") {
		return "", false
	}
	payload := raw[comma+1:]
	if strings.Contains(meta, ";base64") {
		b, err := base64.StdEncoding.DecodeString(payload)
		if err != nil {
			return "", false
		}
		return string(b), true
	}
	return payload, true
}
