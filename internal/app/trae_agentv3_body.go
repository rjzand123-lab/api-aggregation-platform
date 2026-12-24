// Trae agent-v3 create_agent_task 请求体构造（CN 个人版主对话新通道）。
package app

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

const (
	traeA3Origin          = "https://api5-normal.mchost.guru"
	traeA3Path            = "/api/agent/v3/create_agent_task"
	traeA3HistoricalImage = "[历史图片（早前轮次已发过，本轮未重新附上）]"
	traeA3TerminalText    = "<available_terminal>\nNo available terminals. Running command will automatically create a new terminal.\n</available_terminal>"
)

// ---- 内容块与图片识别 ----

// errTraeA3Image 当前轮带图：agent-v3 不支持（旧通道已移除）。
var errTraeA3Image = errors.New("trae agent-v3 不支持当前轮图片")

// traeA3AsMap 安全取对象
func traeA3AsMap(v any) map[string]any {
	m, _ := v.(map[string]any)
	return m
}

// traeA3AsString 安全取字符串
func traeA3AsString(v any) string {
	s, _ := v.(string)
	return s
}

// traeA3TextValue 字符串或内容块数组取文本
func traeA3TextValue(v any) string {
	if arr, ok := v.([]any); ok {
		var sb strings.Builder
		for _, part := range arr {
			if s, ok := part.(string); ok {
				sb.WriteString(s)
				continue
			}
			if m := traeA3AsMap(part); m != nil {
				sb.WriteString(traeA3AsString(m["text"]))
			}
		}
		return sb.String()
	}
	if s, ok := v.(string); ok {
		return s
	}
	return ""
}

// traeA3ContentParts 内容归一成块数组
func traeA3ContentParts(content any) []any {
	switch v := content.(type) {
	case nil:
		return nil
	case string:
		return []any{map[string]any{"type": "text", "text": v}}
	case []any:
		return v
	case map[string]any:
		return []any{v}
	default:
		return []any{map[string]any{"type": "text", "text": fmt.Sprint(v)}}
	}
}

// traeA3TextOfPart 单个内容块取文本
func traeA3TextOfPart(part any) string {
	if s, ok := part.(string); ok {
		return s
	}
	m := traeA3AsMap(part)
	if m == nil {
		return ""
	}
	tp := strings.ToLower(strings.TrimSpace(traeA3AsString(m["type"])))
	if tp == "text" || tp == "input_text" || tp == "output_text" {
		if v, ok := m["text"]; ok && v != nil {
			return fmt.Sprint(v)
		}
		if v, ok := m["content"]; ok && v != nil {
			return fmt.Sprint(v)
		}
		return ""
	}
	if tp == "" {
		if v, ok := m["text"]; ok {
			return traeA3AsString(v)
		}
	}
	return ""
}

// traeA3ImageURLOfPart 内容块是否图片（返回 URL 或任意非空标记）
func traeA3ImageURLOfPart(part any) string {
	m := traeA3AsMap(part)
	if m == nil {
		return ""
	}
	if v, ok := m["image_url"]; ok {
		if s, ok := v.(string); ok && s != "" {
			return s
		}
		if im := traeA3AsMap(v); im != nil {
			if s, ok := im["url"].(string); ok && s != "" {
				return s
			}
		}
	}
	tp := strings.ToLower(strings.TrimSpace(traeA3AsString(m["type"])))
	if tp == "image_url" || tp == "image" || tp == "input_image" || m["image_url"] != nil {
		for _, key := range []string{"url", "image", "data"} {
			if s, ok := m[key].(string); ok && s != "" {
				return s
			}
			if sub := traeA3AsMap(m[key]); sub != nil {
				if s, ok := sub["url"].(string); ok && s != "" {
					return s
				}
			}
		}
	}
	return ""
}

// traeA3RenderContent 渲染一条消息的文本；当前轮带图返回 errTraeA3Image
func traeA3RenderContent(content any, current bool) (string, error) {
	pieces := make([]string, 0, 4)
	for _, part := range traeA3ContentParts(content) {
		if traeA3ImageURLOfPart(part) != "" {
			if current {
				return "", errTraeA3Image
			}
			pieces = append(pieces, traeA3HistoricalImage)
			continue
		}
		if text := traeA3TextOfPart(part); text != "" {
			pieces = append(pieces, text)
		}
	}
	return strings.TrimSpace(strings.Join(pieces, "\n")), nil
}

// traeA3CallNames 工具调用 id → 名称
func traeA3CallNames(messages []any) map[string]string {
	names := map[string]string{}
	for _, raw := range messages {
		m := traeA3AsMap(raw)
		if m == nil {
			continue
		}
		calls, _ := m["tool_calls"].([]any)
		for _, rc := range calls {
			call := traeA3AsMap(rc)
			fn := traeA3AsMap(call["function"])
			if call == nil || fn == nil {
				continue
			}
			id, name := traeA3AsString(call["id"]), traeA3AsString(fn["name"])
			if id != "" && name != "" {
				names[id] = name
			}
		}
	}
	return names
}

// traeA3TurnStart 最后一段连续 user 消息的起点；末尾非 user 返回 len
func traeA3TurnStart(messages []any) int {
	if len(messages) == 0 {
		return 0
	}
	last := traeA3AsMap(messages[len(messages)-1])
	if last == nil || strings.ToLower(strings.TrimSpace(traeA3AsString(last["role"]))) != "user" {
		return len(messages)
	}
	start := len(messages) - 1
	for start > 0 {
		prev := traeA3AsMap(messages[start-1])
		if prev != nil && strings.ToLower(strings.TrimSpace(traeA3AsString(prev["role"]))) == "user" {
			start--
		} else {
			break
		}
	}
	return start
}

// traeA3HasCurrentImage 当前轮是否带图
func traeA3HasCurrentImage(messages []any) bool {
	start := traeA3TurnStart(messages)
	for i := start; i < len(messages); i++ {
		m := traeA3AsMap(messages[i])
		if m == nil {
			continue
		}
		for _, part := range traeA3ContentParts(m["content"]) {
			if traeA3ImageURLOfPart(part) != "" {
				return true
			}
		}
	}
	return false
}

// ---- 消息拉平 ----

// traeA3CallArgs 取工具调用参数（字符串或 JSON 化）
func traeA3CallArgs(v any, empty string) string {
	if v == nil {
		return empty
	}
	if s, ok := v.(string); ok {
		return s
	}
	b, err := json.Marshal(v)
	if err != nil {
		return empty
	}
	return string(b)
}

// traeA3AssistantCalls 收集 assistant 消息里的工具调用
func traeA3AssistantCalls(m map[string]any) []any {
	calls := make([]any, 0, 2)
	if arr, ok := m["tool_calls"].([]any); ok {
		calls = append(calls, arr...)
	}
	if fc, ok := m["function_call"].(map[string]any); ok {
		calls = append(calls, map[string]any{"id": m["tool_call_id"], "function": fc})
	}
	return calls
}

// traeA3FlattenMessages 普通轮次（末尾为 user）的文本拉平
func traeA3FlattenMessages(messages []any) (prompt, system string, err error) {
	turnStart := traeA3TurnStart(messages)
	callNames := traeA3CallNames(messages)
	blocks := make([]string, 0, len(messages))
	systems := make([]string, 0, 2)
	sawNonSystem := false
	for i, raw := range messages {
		m := traeA3AsMap(raw)
		if m == nil {
			continue
		}
		role := strings.ToLower(strings.TrimSpace(traeA3AsString(m["role"])))
		if role == "system" || role == "developer" {
			text, rerr := traeA3RenderContent(m["content"], false)
			if rerr != nil {
				return "", "", rerr
			}
			if text != "" {
				systems = append(systems, text)
			}
			continue
		}
		sawNonSystem = true
		switch role {
		case "user":
			text, rerr := traeA3RenderContent(m["content"], i >= turnStart)
			if rerr != nil {
				return "", "", rerr
			}
			blocks = append(blocks, "User: "+text)
		case "assistant":
			text, rerr := traeA3RenderContent(m["content"], false)
			if rerr != nil {
				return "", "", rerr
			}
			block := "Assistant: " + text
			if text == "" && m["tool_calls"] == nil && m["function_call"] == nil {
				block = "Assistant:"
			}
			for _, rc := range traeA3AssistantCalls(m) {
				call := traeA3AsMap(rc)
				if call == nil {
					continue
				}
				fn := traeA3AsMap(call["function"])
				name := traeA3AsString(fn["name"])
				if name == "" {
					name = traeA3AsString(call["name"])
				}
				rawArgs := fn["arguments"]
				if rawArgs == nil {
					rawArgs = call["arguments"]
				}
				id := traeA3AsString(call["id"])
				if id == "" {
					id = traeA3AsString(call["call_id"])
				}
				block += fmt.Sprintf("\n[Assistant called tool %s (call_id=%s) with arguments: %s]",
					strings.TrimSpace(name), id, traeA3CallArgs(rawArgs, ""))
			}
			blocks = append(blocks, block)
		case "tool", "function":
			text, rerr := traeA3RenderContent(m["content"], false)
			if rerr != nil {
				return "", "", rerr
			}
			id := traeA3AsString(m["tool_call_id"])
			if id == "" {
				id = traeA3AsString(m["call_id"])
			}
			name := strings.TrimSpace(traeA3AsString(m["name"]))
			if name == "" {
				name = callNames[id]
			}
			head := "Tool result (call_id=" + id
			if name != "" {
				head += ", name=" + name
			}
			blocks = append(blocks, head+"):\n"+text)
		default:
			text, rerr := traeA3RenderContent(m["content"], false)
			if rerr != nil {
				return "", "", rerr
			}
			if role == "" {
				role = "user"
			}
			blocks = append(blocks, role+": "+text)
		}
	}
	if !sawNonSystem || len(blocks) == 0 {
		return "", "", errors.New("messages must contain a non-system message")
	}
	return strings.Join(blocks, "\n\n"), strings.Join(systems, "\n\n"), nil
}

// traeA3FlattenForTask 末轮为工具结果时用 transcript 续轮
func traeA3FlattenForTask(messages []any) (prompt, system string, err error) {
	systems := make([]string, 0, 2)
	turns := make([]map[string]any, 0, len(messages))
	for _, raw := range messages {
		m := traeA3AsMap(raw)
		if m == nil {
			continue
		}
		role := strings.ToLower(strings.TrimSpace(traeA3AsString(m["role"])))
		if role == "system" || role == "developer" {
			text, rerr := traeA3RenderContent(m["content"], false)
			if rerr != nil {
				return "", "", rerr
			}
			if text != "" {
				systems = append(systems, text)
			}
			continue
		}
		turns = append(turns, m)
	}
	if len(turns) == 0 {
		return "", "", errors.New("messages must contain a non-system message")
	}
	lastRole := strings.ToLower(strings.TrimSpace(traeA3AsString(turns[len(turns)-1]["role"])))
	if lastRole == "user" {
		return traeA3FlattenMessages(messages)
	}
	formatted := make([]string, 0, len(turns))
	for _, m := range turns {
		role := strings.ToLower(strings.TrimSpace(traeA3AsString(m["role"])))
		text, rerr := traeA3RenderContent(m["content"], false)
		if rerr != nil {
			return "", "", rerr
		}
		switch role {
		case "assistant":
			parts := make([]string, 0, 3)
			if text != "" {
				parts = append(parts, "Assistant: "+text)
			}
			for _, rc := range traeA3AssistantCalls(m) {
				call := traeA3AsMap(rc)
				if call == nil {
					continue
				}
				fn := traeA3AsMap(call["function"])
				name := traeA3AsString(fn["name"])
				if name == "" {
					name = traeA3AsString(call["name"])
				}
				if name == "" {
					name = "tool"
				}
				rawArgs := fn["arguments"]
				if rawArgs == nil {
					rawArgs = call["arguments"]
				}
				id := traeA3AsString(call["id"])
				if id == "" {
					id = traeA3AsString(call["call_id"])
				}
				parts = append(parts, fmt.Sprintf("Assistant [tool_call %s(%s)]: %s",
					strings.TrimSpace(name), id, traeA3CallArgs(rawArgs, "{}")))
			}
			if len(parts) == 0 {
				parts = append(parts, "Assistant:")
			}
			formatted = append(formatted, strings.Join(parts, "\n\n"))
		case "tool", "function":
			id := traeA3AsString(m["tool_call_id"])
			if id == "" {
				id = traeA3AsString(m["call_id"])
			}
			formatted = append(formatted, fmt.Sprintf("Tool(%s): %s", id, text))
		case "user":
			formatted = append(formatted, "User: "+text)
		default:
			if role == "" {
				role = "user"
			}
			formatted = append(formatted, role+": "+text)
		}
	}
	transcript := strings.Join(formatted, "\n\n")
	prompt = "## Conversation Transcript\n\n" + transcript +
		"\n\nContinue directly from the latest tool outputs above. Do NOT re-read files already shown in the transcript unless they changed."
	return prompt, strings.Join(systems, "\n\n"), nil
}

// ---- 工具声明与渲染变量 ----

// traeA3ToolSpecs OpenAI tools → mcp_tool_list / mcp_tool_name / available_tool_list
func traeA3ToolSpecs(body map[string]any) (servers []any, names map[string]any, allowed map[string]bool, available []string) {
	servers = []any{}
	names = map[string]any{}
	allowed = map[string]bool{}
	available = []string{}
	choiceName := ""
	if choice, ok := body["tool_choice"].(string); ok {
		lower := strings.ToLower(strings.TrimSpace(choice))
		if lower == "none" {
			return
		}
		if lower != "" && lower != "auto" && lower != "required" && lower != "any" {
			choiceName = strings.TrimSpace(choice)
		}
	} else if cm := traeA3AsMap(body["tool_choice"]); cm != nil {
		fn := traeA3AsMap(cm["function"])
		if fn == nil {
			fn = cm
		}
		if s, ok := fn["name"].(string); ok && strings.TrimSpace(s) != "" {
			choiceName = strings.TrimSpace(s)
		}
	}
	tools, _ := body["tools"].([]any)
	specs := make([]any, 0, len(tools))
	toolNames := make([]string, 0, len(tools))
	seen := map[string]bool{}
	for _, rawTool := range tools {
		tool := traeA3AsMap(rawTool)
		if tool == nil {
			continue
		}
		fn := traeA3AsMap(tool["function"])
		if fn == nil {
			fn = tool
		}
		name := strings.TrimSpace(traeA3AsString(fn["name"]))
		if name == "" || seen[name] || (choiceName != "" && name != choiceName) {
			continue
		}
		schema := `{"type":"object","properties":{}}`
		switch p := fn["parameters"].(type) {
		case string:
			if json.Valid([]byte(p)) {
				schema = p
			}
		case map[string]any:
			if b, err := json.Marshal(p); err == nil {
				schema = string(b)
			}
		}
		specs = append(specs, map[string]any{
			"name": name, "label": name, "full_label": "client_" + name,
			"description": traeA3AsString(fn["description"]), "input_schema": schema,
		})
		toolNames = append(toolNames, name)
		seen[name] = true
		allowed[name] = true
	}
	if len(specs) == 0 {
		return
	}
	servers = []any{map[string]any{
		"server_name": "client", "server_label": "client",
		"defer_loading": false, "defer_loading_server_name": "client",
		"tools": specs,
	}}
	cn := make([]any, 0, len(toolNames))
	for _, n := range toolNames {
		cn = append(cn, n)
		available = append(available, "client_"+n)
	}
	names = map[string]any{"client": cn}
	return
}

// traeA3ConversationID 由首条 user 消息派生稳定会话号（UUID v4 形状）
func traeA3ConversationID(messages []any, scope string) string {
	first := ""
	for _, raw := range messages {
		m := traeA3AsMap(raw)
		if m == nil || strings.ToLower(strings.TrimSpace(traeA3AsString(m["role"]))) != "user" {
			continue
		}
		content := m["content"]
		if s, ok := content.(string); ok && strings.TrimSpace(s) != "" {
			first = strings.TrimSpace(s)
			break
		}
		if arr, ok := content.([]any); ok {
			parts := make([]string, 0, len(arr))
			for _, part := range arr {
				if s, ok := part.(string); ok {
					parts = append(parts, s)
					continue
				}
				if text := traeA3TextOfPart(part); text != "" {
					parts = append(parts, text)
					continue
				}
				if url := traeA3ImageURLOfPart(part); url != "" {
					h := sha256.Sum256([]byte(url))
					parts = append(parts, "[image:"+hex.EncodeToString(h[:])[:16]+"]")
				}
			}
			first = strings.TrimSpace(strings.Join(parts, "\n"))
			if first != "" {
				break
			}
		} else if cm := traeA3AsMap(content); cm != nil {
			text := traeA3TextOfPart(cm)
			if text == "" {
				text = traeA3AsString(cm["content"])
			}
			first = strings.TrimSpace(text)
			if first != "" {
				break
			}
		}
	}
	if first == "" {
		head := messages
		if len(messages) > 0 {
			head = messages[:1]
		}
		if b, err := json.Marshal(head); err == nil {
			first = string(b)
		}
	}
	basis := "agent-v3-first|" + scope + "|" + first
	sum := sha256.Sum256([]byte(basis))
	raw := sum[:16]
	raw[6] = (raw[6] & 0x0f) | 0x40
	raw[8] = (raw[8] & 0x3f) | 0x80
	h := hex.EncodeToString(raw)
	return h[0:8] + "-" + h[8:12] + "-" + h[12:16] + "-" + h[16:20] + "-" + h[20:32]
}

// traeA3Variables agent-v3 render_context.variables 模板
func traeA3Variables(uid, deviceID, model, prompt, system string, prof map[string]string) map[string]any {
	loc := time.FixedZone("Asia/Shanghai", 8*3600)
	now := time.Now().In(loc)
	date := now.Format("2006-01-02")
	currentTime := strings.ReplaceAll(date, "-", "") + " 00:00:00, " + now.Weekday().String()
	osVersion := prof["osVersion"]
	systemType := "Windows"
	shell := "powershell7+"
	if prof["deviceType"] == "mac" || prof["deviceType"] == "macos" || prof["deviceType"] == "darwin" {
		systemType, shell = "macOS", "zsh"
	} else if prof["deviceType"] == "linux" {
		systemType, shell = "Linux", "bash"
	}
	var customPrompt any
	if system != "" {
		customPrompt = system
	}
	uniqueUser := deviceID
	if uniqueUser == "" {
		uniqueUser = uid
	}
	return map[string]any{
		"agent_name": "Agent", "agent_type": "solo_agent", "is_solo_mode": true,
		"is_in_chat_mode": false, "is_in_plan_v2": true, "finish_tool_name": "finish",
		"response_can_be_text": true, "native_function_call": true, "is_auto_mode": false,
		"powered_by": model, "date": date, "current_time": currentTime,
		"user_timezone": "Asia/Shanghai", "workspace_folder": "", "workspace_folders": "",
		"workspace_rule": "", "global_rule": "", "left_turns": nil,
		"enable_multi_agent_reader": false, "sub_agents": nil, "parent_agent_instruction": nil,
		"user_auto_run_prompt": nil, "custom_agent_prompt": customPrompt,
		"system_type": systemType, "locale": "zh-cn", "language_settings": "zh-cn",
		"environment_context": "", "os_version": osVersion, "available_commands": nil,
		"actived_environments": "", "supported_environments": "", "init_env_enabled": "true",
		"has_terminal_info": true, "max_terminals_count": 5, "available_terminals_count": 0,
		"available_terminals": traeA3TerminalText, "terminal_shell_type": shell,
		"memory_info": nil, "project_chat_memory_folder": "", "chat_memory_folder": "",
		"project_id_for_chat_memory": "", "enable_chat_memory_with_history": false,
		"enable_todo_list": true, "empty_todo_list": true, "current_filename": "",
		"brand": "Trae", "hash_workspace": false, "hash_code": 0, "hash_file": 0, "hash_folder": 0,
		"is_command": false, "identifier": "", "is_inline_chat": false, "badge_clickable": true,
		"workspace_path": "", "file_path": nil, "is_workspace_folder_changed": false,
		"is_worktree": false, "home_dir": "", "unique_user_id": uniqueUser, "workspace_id": "",
		"user_data_dir": "", "skills_dir": nil, "vm_session_base_dir": nil, "work_dir": nil,
		"upload_dir": nil, "design_libraries_dir": nil, "enable_terminal_tool": nil,
		"enable_plan_mode": nil, "language": "", "raw_input": prompt, "input": prompt,
		"user_input": prompt, "doc_type": "", "sandbox_mode_enabled": "true",
		"sandbox_filesystem_config": "", "sandbox_network_config": nil, "ralph_loop_context": nil,
		"is_scheduled_task": nil,
	}
}
