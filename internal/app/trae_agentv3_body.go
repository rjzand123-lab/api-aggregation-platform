// Trae agent-v3 create_agent_task 的请求体组装：消息转写、工具声明、
// render_context.variables 与会话号派生。
//
// 说明：本文件字段名（agent_type / config_name / mcp_tool_list ...）是上游
// create_agent_task 协议的公开事实；内部函数拆分与提示词措辞是本项目自写的。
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
	traeA3Origin = "https://api5-normal.mchost.guru"
	traeA3Path   = "/api/agent/v3/create_agent_task"

	// 历史轮图片替换占位（当前轮图片不支持，见 traeA3HasCurrentImage）
	// 与渲染变量里的终端说明文本：都属于发给上游的固定文案。
	traeA3HistoricalImage = "[历史图片（早前轮次已发过，本轮未重新附上）]"
	traeA3TerminalText    = "<available_terminal>\nNo available terminals. Running command will automatically create a new terminal.\n</available_terminal>"

	// errTraeA3Image 当前轮带图：agent-v3 不支持（旧通道已移除）。
	errTraeA3ImageText = "trae agent-v3 不支持当前轮图片"
)

// errTraeA3Image 当前轮带图的拒绝错误
var errTraeA3Image = errors.New(errTraeA3ImageText)

// ---- 通用取值 ----

// traeA3Obj 把任意值当 JSON 对象取（不是对象返回 nil）
func traeA3Obj(v any) map[string]any {
	if m, ok := v.(map[string]any); ok {
		return m
	}
	return nil
}

// traeA3Str 把任意值当字符串取（非字符串返回空串）
func traeA3Str(v any) string {
	if s, ok := v.(string); ok {
		return s
	}
	return ""
}

// traeA3JoinText 字符串或内容块数组拼文本
func traeA3JoinText(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case []any:
		var b strings.Builder
		for _, item := range x {
			if s, ok := item.(string); ok {
				b.WriteString(s)
				continue
			}
			if m := traeA3Obj(item); m != nil {
				b.WriteString(traeA3Str(m["text"]))
			}
		}
		return b.String()
	}
	return ""
}

// ---- 内容块 ----

// traeA3Parts 把 message.content 归一成内容块列表
func traeA3Parts(content any) []any {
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

// traeA3PartText 单个内容块的文本（text/input_text/output_text 或裸 text 字段）
func traeA3PartText(part any) string {
	if s, ok := part.(string); ok {
		return s
	}
	m := traeA3Obj(part)
	if m == nil {
		return ""
	}
	switch strings.ToLower(strings.TrimSpace(traeA3Str(m["type"]))) {
	case "text", "input_text", "output_text":
		if v, ok := firstNonNil(m, "text", "content"); ok {
			return fmt.Sprint(v)
		}
		return ""
	case "":
		return traeA3Str(m["text"])
	}
	return ""
}

// traeA3PartImage 内容块若是图片则返回 URL 或非空标记
func traeA3PartImage(part any) string {
	m := traeA3Obj(part)
	if m == nil {
		return ""
	}
	if s := traeA3ImageFromValue(m["image_url"]); s != "" {
		return s
	}
	typ := strings.ToLower(strings.TrimSpace(traeA3Str(m["type"])))
	if typ != "image_url" && typ != "image" && typ != "input_image" && m["image_url"] == nil {
		return ""
	}
	for _, key := range []string{"url", "image", "data"} {
		if v, ok := m[key]; ok {
			if s := traeA3ImageFromValue(v); s != "" {
				return s
			}
		}
	}
	return ""
}

// traeA3ImageFromValue 从 image_url 字符串/对象或 url 字段取图片地址
func traeA3ImageFromValue(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case map[string]any:
		return traeA3Str(x["url"])
	}
	return ""
}

// traeA3RenderMsg 渲染一条消息的文本；current 为真时遇图报 errTraeA3Image，
// 否则历史图片替换为占位文本。
func traeA3RenderMsg(content any, current bool) (string, error) {
	lines := make([]string, 0, 4)
	for _, part := range traeA3Parts(content) {
		if traeA3PartImage(part) != "" {
			if current {
				return "", errTraeA3Image
			}
			lines = append(lines, traeA3HistoricalImage)
			continue
		}
		if text := traeA3PartText(part); text != "" {
			lines = append(lines, text)
		}
	}
	return strings.TrimSpace(strings.Join(lines, "\n")), nil
}

// firstNonNil 依次取第一个存在且非 nil 的字段
func firstNonNil(m map[string]any, keys ...string) (any, bool) {
	for _, k := range keys {
		if v, ok := m[k]; ok && v != nil {
			return v, true
		}
	}
	return nil, false
}

// ---- 消息结构工具 ----

// traeA3Role 归一消息角色（小写去空白）
func traeA3Role(m map[string]any) string {
	return strings.ToLower(strings.TrimSpace(traeA3Str(m["role"])))
}

// traeA3CalledTools 收集 assistant 消息里的工具调用（tool_calls + function_call）
func traeA3CalledTools(m map[string]any) []any {
	out := make([]any, 0, 2)
	if arr, ok := m["tool_calls"].([]any); ok {
		out = append(out, arr...)
	}
	if fc, ok := m["function_call"].(map[string]any); ok {
		out = append(out, map[string]any{"id": m["tool_call_id"], "function": fc})
	}
	return out
}

// traeA3CallToolName 从工具调用条目取工具名
func traeA3CallToolName(call map[string]any) string {
	if fn := traeA3Obj(call["function"]); fn != nil {
		if name := traeA3Str(fn["name"]); name != "" {
			return name
		}
	}
	return traeA3Str(call["name"])
}

// traeA3CallToolID 从工具调用条目取调用 id
func traeA3CallToolID(call map[string]any) string {
	if id := traeA3Str(call["id"]); id != "" {
		return id
	}
	return traeA3Str(call["call_id"])
}

// traeA3CallToolArgs 从工具调用条目取参数原值
func traeA3CallToolArgs(call map[string]any) any {
	if fn := traeA3Obj(call["function"]); fn != nil {
		if v, ok := fn["arguments"]; ok && v != nil {
			return v
		}
	}
	return call["arguments"]
}

// traeA3ToolNameIndex id → 工具名（用于给没有 name 的 tool 结果补名）
func traeA3ToolNameIndex(messages []any) map[string]string {
	index := map[string]string{}
	for _, raw := range messages {
		m := traeA3Obj(raw)
		if m == nil {
			continue
		}
		calls, _ := m["tool_calls"].([]any)
		for _, rc := range calls {
			call := traeA3Obj(rc)
			if call == nil {
				continue
			}
			fn := traeA3Obj(call["function"])
			if fn == nil {
				continue
			}
			if id, name := traeA3Str(call["id"]), traeA3Str(fn["name"]); id != "" && name != "" {
				index[id] = name
			}
		}
	}
	return index
}

// traeA3ArgsText 参数原值转文本（字符串原样，结构 JSON 序列化）
func traeA3ArgsText(v any, empty string) string {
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

// traeA3LastUserBatch 末尾连续 user 消息的起始下标；末尾不是 user 返回 len。
func traeA3LastUserBatch(messages []any) int {
	if len(messages) == 0 {
		return 0
	}
	last := traeA3Obj(messages[len(messages)-1])
	if last == nil || traeA3Role(last) != "user" {
		return len(messages)
	}
	start := len(messages) - 1
	for start > 0 {
		if prev := traeA3Obj(messages[start-1]); prev != nil && traeA3Role(prev) == "user" {
			start--
			continue
		}
		break
	}
	return start
}

// traeA3HasCurrentImage 当前轮是否带图
func traeA3HasCurrentImage(messages []any) bool {
	for i := traeA3LastUserBatch(messages); i < len(messages); i++ {
		m := traeA3Obj(messages[i])
		if m == nil {
			continue
		}
		for _, part := range traeA3Parts(m["content"]) {
			if traeA3PartImage(part) != "" {
				return true
			}
		}
	}
	return false
}

// ---- 消息拉平 ----

// traeA3FlattenMessages 普通轮次（末尾为 user）的文本拉平
func traeA3FlattenMessages(messages []any) (prompt, system string, err error) {
	turnStart := traeA3LastUserBatch(messages)
	callNames := traeA3ToolNameIndex(messages)
	blocks := make([]string, 0, len(messages))
	systems := make([]string, 0, 2)
	sawNonSystem := false
	for i, raw := range messages {
		m := traeA3Obj(raw)
		if m == nil {
			continue
		}
		role := traeA3Role(m)
		if role == "system" || role == "developer" {
			text, rerr := traeA3RenderMsg(m["content"], false)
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
			text, rerr := traeA3RenderMsg(m["content"], i >= turnStart)
			if rerr != nil {
				return "", "", rerr
			}
			blocks = append(blocks, "User: "+text)
		case "assistant":
			text, rerr := traeA3RenderMsg(m["content"], false)
			if rerr != nil {
				return "", "", rerr
			}
			block := "Assistant: " + text
			if text == "" && m["tool_calls"] == nil && m["function_call"] == nil {
				block = "Assistant:"
			}
			for _, rc := range traeA3CalledTools(m) {
				call := traeA3Obj(rc)
				if call == nil {
					continue
				}
				name := traeA3CallToolName(call)
				block += fmt.Sprintf("\n[Assistant called tool %s (call_id=%s) with arguments: %s]",
					strings.TrimSpace(name), traeA3CallToolID(call), traeA3ArgsText(traeA3CallToolArgs(call), ""))
			}
			blocks = append(blocks, block)
		case "tool", "function":
			text, rerr := traeA3RenderMsg(m["content"], false)
			if rerr != nil {
				return "", "", rerr
			}
			id := traeA3Str(m["tool_call_id"])
			if id == "" {
				id = traeA3Str(m["call_id"])
			}
			name := strings.TrimSpace(traeA3Str(m["name"]))
			if name == "" {
				name = callNames[id]
			}
			head := "Tool result (call_id=" + id
			if name != "" {
				head += ", name=" + name
			}
			blocks = append(blocks, head+"):\n"+text)
		default:
			text, rerr := traeA3RenderMsg(m["content"], false)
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
		return "", "", errors.New("messages 至少需要一条非 system 消息")
	}
	return strings.Join(blocks, "\n\n"), strings.Join(systems, "\n\n"), nil
}

// traeA3FlattenForTask 末轮为工具结果时改用 transcript 形式续轮
func traeA3FlattenForTask(messages []any) (prompt, system string, err error) {
	systems := make([]string, 0, 2)
	turns := make([]map[string]any, 0, len(messages))
	for _, raw := range messages {
		m := traeA3Obj(raw)
		if m == nil {
			continue
		}
		if role := traeA3Role(m); role == "system" || role == "developer" {
			text, rerr := traeA3RenderMsg(m["content"], false)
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
		return "", "", errors.New("messages 至少需要一条非 system 消息")
	}
	if traeA3Role(turns[len(turns)-1]) == "user" {
		return traeA3FlattenMessages(messages)
	}
	segments := make([]string, 0, len(turns))
	for _, m := range turns {
		role := traeA3Role(m)
		text, rerr := traeA3RenderMsg(m["content"], false)
		if rerr != nil {
			return "", "", rerr
		}
		switch role {
		case "assistant":
			parts := make([]string, 0, 3)
			if text != "" {
				parts = append(parts, "Assistant: "+text)
			}
			for _, rc := range traeA3CalledTools(m) {
				call := traeA3Obj(rc)
				if call == nil {
					continue
				}
				name := traeA3CallToolName(call)
				if name == "" {
					name = "tool"
				}
				parts = append(parts, fmt.Sprintf("Assistant [tool_call %s(%s)]: %s",
					strings.TrimSpace(name), traeA3CallToolID(call), traeA3ArgsText(traeA3CallToolArgs(call), "{}")))
			}
			if len(parts) == 0 {
				parts = append(parts, "Assistant:")
			}
			segments = append(segments, strings.Join(parts, "\n\n"))
		case "tool", "function":
			id := traeA3Str(m["tool_call_id"])
			if id == "" {
				id = traeA3Str(m["call_id"])
			}
			segments = append(segments, fmt.Sprintf("Tool(%s): %s", id, text))
		case "user":
			segments = append(segments, "User: "+text)
		default:
			if role == "" {
				role = "user"
			}
			segments = append(segments, role+": "+text)
		}
	}
	prompt = "## Conversation Transcript\n\n" + strings.Join(segments, "\n\n") +
		"\n\nContinue from the latest tool results above; don't re-read files already in the transcript unless they changed."
	return prompt, strings.Join(systems, "\n\n"), nil
}

// ---- 工具声明与渲染变量 ----

// traeA3PickedTool 客户端强制指定的工具名（tool_choice 为对象/字符串时）；空表示不限
func traeA3PickedTool(body map[string]any) string {
	switch choice := body["tool_choice"].(type) {
	case string:
		lower := strings.ToLower(strings.TrimSpace(choice))
		switch lower {
		case "", "auto", "required", "any":
			return ""
		}
		if lower == "none" {
			return "none"
		}
		return strings.TrimSpace(choice)
	case map[string]any:
		fn := traeA3Obj(choice["function"])
		if fn == nil {
			fn = choice
		}
		return strings.TrimSpace(traeA3Str(fn["name"]))
	}
	return ""
}

// traeA3ToolSpecs 把 OpenAI tools 转成 agent-v3 的 MCP 工具声明
func traeA3ToolSpecs(body map[string]any) (servers []any, names map[string]any, allowed map[string]bool, available []string) {
	servers = []any{}
	names = map[string]any{}
	allowed = map[string]bool{}
	available = []string{}
	picked := traeA3PickedTool(body)
	if picked == "none" {
		return
	}
	tools, _ := body["tools"].([]any)
	specs := make([]any, 0, len(tools))
	toolNames := make([]string, 0, len(tools))
	seen := map[string]bool{}
	for _, rawTool := range tools {
		tool := traeA3Obj(rawTool)
		if tool == nil {
			continue
		}
		fn := traeA3Obj(tool["function"])
		if fn == nil {
			fn = tool
		}
		name := strings.TrimSpace(traeA3Str(fn["name"]))
		if name == "" || seen[name] || (picked != "" && name != picked) {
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
			"description": traeA3Str(fn["description"]), "input_schema": schema,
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
		m := traeA3Obj(raw)
		if m == nil || traeA3Role(m) != "user" {
			continue
		}
		switch content := m["content"].(type) {
		case string:
			first = strings.TrimSpace(content)
		case []any:
			parts := make([]string, 0, len(content))
			for _, part := range content {
				if s, ok := part.(string); ok {
					parts = append(parts, s)
					continue
				}
				if text := traeA3PartText(part); text != "" {
					parts = append(parts, text)
					continue
				}
				if url := traeA3PartImage(part); url != "" {
					h := sha256.Sum256([]byte(url))
					parts = append(parts, "[image:"+hex.EncodeToString(h[:])[:16]+"]")
				}
			}
			first = strings.TrimSpace(strings.Join(parts, "\n"))
		case map[string]any:
			text := traeA3PartText(content)
			if text == "" {
				text = traeA3Str(content["content"])
			}
			first = strings.TrimSpace(text)
		}
		if first != "" {
			break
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
	sum := sha256.Sum256([]byte("trae-agent-v3-session|" + scope + "|" + first))
	raw := sum[:16]
	raw[6] = (raw[6] & 0x0f) | 0x40
	raw[8] = (raw[8] & 0x3f) | 0x80
	h := hex.EncodeToString(raw)
	return h[0:8] + "-" + h[8:12] + "-" + h[12:16] + "-" + h[16:20] + "-" + h[20:32]
}

// traeA3ShellFor 设备类型对应的系统名与 shell 名
func traeA3ShellFor(deviceType string) (systemType, shell string) {
	switch strings.ToLower(strings.TrimSpace(deviceType)) {
	case "mac", "macos", "darwin":
		return "macOS", "zsh"
	case "linux":
		return "Linux", "bash"
	}
	return "Windows", "powershell7+"
}

// traeA3Variables agent-v3 render_context.variables 模板
func traeA3Variables(uid, deviceID, model, prompt, system string, prof map[string]string) map[string]any {
	now := time.Now().In(time.FixedZone("Asia/Shanghai", 8*3600))
	date := now.Format("2006-01-02")
	currentTime := strings.ReplaceAll(date, "-", "") + " 00:00:00, " + now.Weekday().String()
	systemType, shell := traeA3ShellFor(prof["deviceType"])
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
		"environment_context": "", "os_version": prof["osVersion"], "available_commands": nil,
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
