// Gemini CLI 消息/工具/响应转换（protocol=gemini-cli 专用）。
//
// 三块内容：
//  1. OpenAI chat messages → Gemini 原生 contents（含 systemInstruction 抽取）
//  2. OpenAI tools → Gemini functionDeclarations（JSON Schema 白名单清洗）
//  3. Code Assist 响应/SSE → OpenAI chat 形状
//
// 对齐 PHP common/geminicli-{messages,tools,response,stream}.php。
//
// 转换规则照抄参考实现 justlovemaki/AIClient2API：
//
//	system/developer → systemInstruction.parts[].text
//	user            → {role:'user', parts:[{text} | {inlineData:{mimeType,data}}]}
//	assistant       → {role:'model', parts:[{text} | {functionCall:{name,args,id}}]}
//	tool            → {role:'user', parts:[{functionResponse:{name,response:{result}}}]}
//
// 已知边界：只接受 data: 形式的图片（inlineData），http(s) 图片 URL 不下发
// （上游要求内联字节，抓取外链属于另一件事）。
package app

import (
	"encoding/json"
	"strconv"
	"strings"
)

// GeminiContents 转换结果
type GeminiContents struct {
	Contents          []any          `json:"contents"`
	SystemInstruction map[string]any `json:"systemInstruction,omitempty"`
}

// GeminiContentParts 单条 content（字符串或 OpenAI 多模态数组）→ Gemini parts
func GeminiContentParts(content any) []any {
	switch c := content.(type) {
	case string:
		if c == "" {
			return nil
		}
		return []any{map[string]any{"text": c}}
	case []any:
		parts := make([]any, 0, len(c))
		for _, raw := range c {
			item, ok := raw.(map[string]any)
			if !ok {
				continue
			}
			typ := strOf(item, "type")
			if typ == "text" || typ == "input_text" {
				if txt, ok := item["text"].(string); ok && txt != "" {
					parts = append(parts, map[string]any{"text": txt})
				}
				continue
			}
			if typ != "image_url" && typ != "input_image" {
				continue
			}
			urlStr := ""
			switch v := item["image_url"].(type) {
			case string:
				urlStr = v
			case map[string]any:
				urlStr = strOf(v, "url")
			}
			if urlStr == "" {
				if s, ok := item["url"].(string); ok {
					urlStr = s
				}
			}
			if !strings.HasPrefix(urlStr, "data:") {
				continue // 外链图片不支持内联
			}
			comma := strings.Index(urlStr, ",")
			if comma < 0 {
				continue
			}
			header := urlStr[5:comma]
			semi := strings.Index(header, ";")
			mime := header
			if semi >= 0 {
				mime = header[:semi]
			}
			if mime == "" {
				continue
			}
			parts = append(parts, map[string]any{
				"inlineData": map[string]any{"mimeType": mime, "data": urlStr[comma+1:]},
			})
		}
		return parts
	}
	return nil
}

// geminiToolCallParts assistant 的 tool_calls → functionCall parts
// （Gemini 侧 args 是对象，不是字符串）
func geminiToolCallParts(msg map[string]any, names map[string]string) []any {
	calls, ok := msg["tool_calls"].([]any)
	if !ok {
		return nil
	}
	parts := make([]any, 0, len(calls))
	for _, raw := range calls {
		tc, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		if typ := strOf(tc, "type"); typ != "" && typ != "function" {
			continue
		}
		fn, _ := tc["function"].(map[string]any)
		name := strings.TrimSpace(strOf(fn, "name"))
		if name == "" {
			continue
		}
		var args any = map[string]any{}
		switch v := fn["arguments"].(type) {
		case string:
			var decoded any
			if json.Unmarshal([]byte(v), &decoded) == nil {
				if m, ok := decoded.(map[string]any); ok {
					args = m
				}
			}
		case map[string]any:
			args = v
		}
		call := map[string]any{"name": name, "args": args}
		if id := strings.TrimSpace(strOf(tc, "id")); id != "" {
			call["id"] = id
			names[id] = name
		}
		parts = append(parts, map[string]any{"functionCall": call})
	}
	return parts
}

// geminiToolResultParts tool 角色消息 → functionResponse parts
// （名字靠前面 assistant 的 tool_calls 回填）
func geminiToolResultParts(msg map[string]any, names map[string]string) []any {
	id := strings.TrimSpace(strOf(msg, "tool_call_id"))
	name := ""
	if id != "" {
		name = names[id]
	}
	if name == "" {
		name = strings.TrimSpace(strOf(msg, "name"))
	}
	if name == "" {
		name = "tool"
	}
	content := ""
	switch v := msg["content"].(type) {
	case string:
		content = v
	case nil:
		content = ""
	default:
		if b, err := json.Marshal(v); err == nil {
			content = string(b)
		}
	}
	return []any{map[string]any{
		"functionResponse": map[string]any{
			"name":     name,
			"response": map[string]any{"result": content},
		},
	}}
}

// GeminiMessagesToContents 整段 messages → {contents, systemInstruction}
//
// 连续同角色合并成一条 content（Gemini 对交替轮次更友好）。
func GeminiMessagesToContents(messages []any) GeminiContents {
	contents := make([]any, 0, len(messages))
	sysParts := make([]any, 0, 2)
	names := map[string]string{}

	for _, raw := range messages {
		msg, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		role := strings.ToLower(strings.TrimSpace(strOf(msg, "role")))
		if role == "system" || role == "developer" {
			sysParts = append(sysParts, GeminiContentParts(msg["content"])...)
			continue
		}
		var parts []any
		gRole := "user"
		switch role {
		case "tool", "function":
			parts = geminiToolResultParts(msg, names)
			gRole = "user"
		case "assistant", "model":
			parts = append(GeminiContentParts(msg["content"]), geminiToolCallParts(msg, names)...)
			gRole = "model"
		default:
			parts = GeminiContentParts(msg["content"])
			gRole = "user"
		}
		if len(parts) == 0 {
			continue
		}
		last := len(contents) - 1
		if last >= 0 {
			if prev, ok := contents[last].(map[string]any); ok && strOf(prev, "role") == gRole {
				if existing, ok := prev["parts"].([]any); ok {
					prev["parts"] = append(existing, parts...)
					continue
				}
			}
		}
		contents = append(contents, map[string]any{"role": gRole, "parts": parts})
	}

	out := GeminiContents{Contents: contents}
	if len(sysParts) > 0 {
		out.SystemInstruction = map[string]any{"parts": sysParts}
	}
	return out
}

// ---------------------------------------------------------------- 工具声明

// geminicliSchemaAllowed Gemini 只认这 7 个 schema 关键字（参考实现 GEMINI_ALLOWED_KEYS）
func geminicliSchemaAllowed() []string {
	return []string{"type", "description", "properties", "required", "enum", "items", "nullable"}
}

func geminicliAllowed(k string) bool {
	for _, v := range geminicliSchemaAllowed() {
		if v == k {
			return true
		}
	}
	return false
}

// GeminiCleanSchema 清洗 JSON Schema：白名单过滤 + type 大写 + enum 只留字符串 + 数组 type 里的 null
func GeminiCleanSchema(schema any) any {
	m, ok := schema.(map[string]any)
	if !ok {
		if list, ok := schema.([]any); ok {
			out := make([]any, 0, len(list))
			for _, v := range list {
				out = append(out, GeminiCleanSchema(v))
			}
			return out
		}
		return schema
	}
	out := map[string]any{}
	for k, v := range m {
		if !geminicliAllowed(k) {
			continue
		}
		switch k {
		case "properties":
			props, ok := v.(map[string]any)
			if !ok {
				continue
			}
			clean := make(map[string]any, len(props))
			for pk, pv := range props {
				clean[pk] = GeminiCleanSchema(pv)
			}
			out["properties"] = clean
		case "items":
			out["items"] = GeminiCleanSchema(v)
		case "enum":
			list, ok := v.([]any)
			if !ok {
				continue
			}
			strs := make([]any, 0, len(list))
			for _, e := range list {
				if s, ok := e.(string); ok {
					strs = append(strs, s)
				}
			}
			if len(strs) > 0 {
				out["enum"] = strs
			}
		case "type":
			var types []string
			switch t := v.(type) {
			case string:
				types = []string{t}
			case []any:
				for _, e := range t {
					if s, ok := e.(string); ok {
						types = append(types, s)
					}
				}
			}
			nullable := false
			for _, t := range types {
				if t == "null" {
					nullable = true
				}
			}
			if nullable {
				out["nullable"] = true
			}
			for _, t := range types {
				if t != "" && t != "null" {
					out["type"] = strings.ToUpper(t)
					break
				}
			}
		default:
			out[k] = v
		}
	}
	return out
}

// GeminiToolDeclarations OpenAI tools → Gemini functionDeclarations
//
// 无工具返回 nil（空数组上游会报 Improperly formed request）。
func GeminiToolDeclarations(tools any) []any {
	list, ok := tools.([]any)
	if !ok || len(list) == 0 {
		return nil
	}
	decls := make([]any, 0, len(list))
	for _, raw := range list {
		t, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		fn, ok := t["function"].(map[string]any)
		if !ok {
			// 兼容扁平 {name, description, parameters} 形状
			if _, has := t["name"]; has {
				fn = t
			} else {
				continue
			}
		}
		name := strings.TrimSpace(strOf(fn, "name"))
		if name == "" {
			continue
		}
		var params any = map[string]any{"type": "OBJECT", "properties": map[string]any{}}
		if p, ok := fn["parameters"]; ok && p != nil {
			if _, isMap := p.(map[string]any); isMap {
				params = GeminiCleanSchema(p)
			}
		} else if p, ok := fn["input_schema"]; ok && p != nil {
			if _, isMap := p.(map[string]any); isMap {
				params = GeminiCleanSchema(p)
			}
		}
		decls = append(decls, map[string]any{
			"name":                 name,
			"description":          truncateString(strOf(fn, "description"), 1024),
			"parametersJsonSchema": params,
		})
	}
	if len(decls) == 0 {
		return nil
	}
	return []any{map[string]any{"functionDeclarations": decls}}
}

// ---------------------------------------------------------------- 响应语义

// geminicliFinishReason Gemini finishReason → OpenAI finish_reason（未列出的按 stop 兜底）
func geminicliFinishReason(fr string, sawTool bool) string {
	if fr == "" {
		return ""
	}
	out := "stop"
	switch fr {
	case "MAX_TOKENS":
		out = "length"
	case "SAFETY", "RECITATION", "BLOCKLIST", "PROHIBITED_CONTENT", "SPII", "MODEL_ARMOR":
		out = "content_filter"
	}
	if out == "stop" && sawTool {
		out = "tool_calls"
	}
	return out
}

// GeminiUnwrap 去掉 Code Assist 的 response 信封；无信封但本身是 Gemini 响应时原样返回
func GeminiUnwrap(j map[string]any) map[string]any {
	if r, ok := j["response"].(map[string]any); ok {
		return r
	}
	if _, ok := j["candidates"]; ok {
		return j
	}
	if _, ok := j["usageMetadata"]; ok {
		return j
	}
	if _, ok := j["promptFeedback"]; ok {
		return j
	}
	return nil
}

// GeminiUsage usageMetadata → OpenAI usage（缺字段补 0，与参考实现一致）
func GeminiUsage(meta map[string]any) map[string]any {
	if meta == nil {
		return nil
	}
	prompt := firstInt(meta, "promptTokenCount")
	out := firstInt(meta, "candidatesTokenCount")
	cached := firstInt(meta, "cachedContentTokenCount")
	total := firstInt(meta, "totalTokenCount")
	if total == 0 && !hasKey(meta, "totalTokenCount") {
		total = prompt + out
	}
	return map[string]any{
		"prompt_tokens":             prompt,
		"completion_tokens":         out,
		"total_tokens":              total,
		"prompt_tokens_details":     map[string]any{"cached_tokens": cached},
		"completion_tokens_details": map[string]any{"reasoning_tokens": firstInt(meta, "thoughtsTokenCount")},
	}
}

// GeminiStreamState 流式转换状态
type GeminiStreamState struct {
	ID        string
	Created   int64
	Model     string
	ToolIndex int
	SawTool   bool
}

// NewGeminiStreamState 初始化流式状态
func NewGeminiStreamState(model string) *GeminiStreamState {
	return &GeminiStreamState{ID: "chatcmpl-" + randomHex(16), Created: nowMs() / 1000, Model: model}
}

// geminiToolDelta 一个 functionCall → OpenAI tool_calls 增量项（序号取自 st，跨 chunk 连续）
func geminiToolDelta(fc map[string]any, st *GeminiStreamState) map[string]any {
	args := fc["args"]
	if args == nil {
		args = map[string]any{}
	}
	id := strings.TrimSpace(strOf(fc, "id"))
	if id == "" {
		id = "call_" + randomHex(12)
	}
	argsStr := ""
	if s, ok := args.(string); ok {
		argsStr = s
	} else if b, err := json.Marshal(args); err == nil {
		argsStr = string(b)
	}
	return map[string]any{
		"index": st.ToolIndex,
		"id":    id,
		"type":  "function",
		"function": map[string]any{
			"name":      strOf(fc, "name"),
			"arguments": argsStr,
		},
	}
}

// GeminiDeltaFromResponse 一份 Gemini 响应（已拆信封）→ delta / finish_reason
//
// 工具调用序号跨 chunk 累加（OpenAI 客户端按 index 合并增量），存于 st。
// 返回 (delta, finish, hasPart)
func GeminiDeltaFromResponse(resp map[string]any, st *GeminiStreamState) (map[string]any, string, bool) {
	var cand map[string]any
	if cands, ok := resp["candidates"].([]any); ok && len(cands) > 0 {
		cand, _ = cands[0].(map[string]any)
	}
	if cand == nil {
		cand = map[string]any{}
	}
	content := ""
	reasoning := ""
	tools := make([]any, 0, 2)
	hasPart := false

	var parts []any
	if c, ok := cand["content"].(map[string]any); ok {
		parts, _ = c["parts"].([]any)
	}
	for _, raw := range parts {
		p, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		if txt, ok := p["text"]; ok {
			hasPart = true
			s, _ := txt.(string)
			if b, _ := p["thought"].(bool); b {
				reasoning += s
			} else {
				content += s
			}
		}
		if fc, ok := p["functionCall"].(map[string]any); ok {
			hasPart = true
			tools = append(tools, geminiToolDelta(fc, st))
			st.ToolIndex++
		}
		// Gemini 3 会先回只带 thoughtSignature 的 part；记为「收到过内容」，避免整段流被判空
		if _, ok := p["thoughtSignature"]; ok {
			hasPart = true
		}
		if _, ok := p["thought_signature"]; ok {
			hasPart = true
		}
	}
	if len(tools) > 0 {
		st.SawTool = true
	}
	finish := geminicliFinishReason(strOf(cand, "finishReason"), st.SawTool)

	delta := map[string]any{}
	if content != "" {
		delta["content"] = content
	}
	if reasoning != "" {
		delta["reasoning_content"] = reasoning
	}
	if len(tools) > 0 {
		delta["tool_calls"] = tools
	}
	return delta, finish, hasPart
}

// GeminiChatChunk 合成一个 chat.completion.chunk 的 SSE 帧
func GeminiChatChunk(st *GeminiStreamState, delta map[string]any, finish any, usage map[string]any) string {
	var deltaVal any = delta
	if len(delta) == 0 {
		deltaVal = map[string]any{}
	}
	obj := map[string]any{
		"id":      st.ID,
		"object":  "chat.completion.chunk",
		"created": st.Created,
		"model":   st.Model,
		"choices": []any{map[string]any{
			"index":         0,
			"delta":         deltaVal,
			"finish_reason": finish,
		}},
	}
	if usage != nil {
		obj["usage"] = usage
	}
	b, err := json.Marshal(obj)
	if err != nil {
		return ""
	}
	return "data: " + string(b) + "\n\n"
}

// GeminiStreamFrame 处理一帧已拼好的 data 文本；出错写 streamErr 并返回空串
func GeminiStreamFrame(payload string, st *GeminiStreamState, streamErr *string) string {
	if payload == "" || payload == "[DONE]" {
		return ""
	}
	var j map[string]any
	if json.Unmarshal([]byte(payload), &j) != nil || j == nil {
		return ""
	}
	if e, ok := j["error"].(map[string]any); ok {
		msg := strOf(e, "message")
		if msg == "" {
			msg = "未知错误"
		}
		*streamErr = "Gemini 上游返回错误：" + msg
		return ""
	}
	resp := GeminiUnwrap(j)
	if resp == nil {
		return ""
	}
	delta, finish, hasPart := GeminiDeltaFromResponse(resp, st)
	var usage map[string]any
	if meta, ok := resp["usageMetadata"].(map[string]any); ok {
		usage = GeminiUsage(meta)
	}
	if !hasPart && finish == "" && usage == nil {
		return ""
	}
	var finishVal any
	if finish != "" {
		finishVal = finish
	}
	return GeminiChatChunk(st, delta, finishVal, usage)
}

// GeminiStreamConverter Code Assist SSE → OpenAI chat SSE 转换器
//
// 按行缓冲（上游给的是任意切块，半帧要留到下一块），空行才是事件边界。
type GeminiStreamConverter struct {
	buf       string
	dataLines []string
	st        *GeminiStreamState
	streamErr string
}

// NewGeminiStreamConverter 构造转换器
func NewGeminiStreamConverter(model string) *GeminiStreamConverter {
	return &GeminiStreamConverter{st: NewGeminiStreamState(model)}
}

// Feed 喂一块数据，返回要发给客户端的 SSE 文本
func (c *GeminiStreamConverter) Feed(chunk string) string {
	c.buf += chunk
	out := strings.Builder{}
	for {
		pos := strings.Index(c.buf, "\n")
		if pos < 0 {
			break
		}
		line := strings.TrimSuffix(c.buf[:pos], "\r")
		c.buf = c.buf[pos+1:]
		if strings.HasPrefix(line, "data:") {
			c.dataLines = append(c.dataLines, strings.TrimSpace(line[5:]))
			continue
		}
		if strings.TrimSpace(line) != "" || len(c.dataLines) == 0 {
			continue // 空行才是事件边界；event:/id:/注释行按 SSE 规范忽略
		}
		payload := strings.Join(c.dataLines, "\n")
		c.dataLines = c.dataLines[:0]
		out.WriteString(GeminiStreamFrame(payload, c.st, &c.streamErr))
		if c.streamErr != "" {
			c.buf = ""
			return out.String()
		}
	}
	return out.String()
}

// SSEError 上游业务错误文案（空串表示无错）
func (c *GeminiStreamConverter) SSEError() string { return c.streamErr }

// Finish 流结束时补齐收尾帧（finish_reason + usage）
func (c *GeminiStreamConverter) Finish() string {
	var finish any
	if c.st.SawTool {
		finish = "tool_calls"
	} else {
		finish = "stop"
	}
	return GeminiChatChunk(c.st, map[string]any{}, finish, nil)
}

// GeminiCompletionFromJSON 非流式：Code Assist 响应体 → chat.completion JSON
//
// 无法识别时原样返回（错误体由上层收敛文案）。
func GeminiCompletionFromJSON(raw string, model string) string {
	var j map[string]any
	if json.Unmarshal([]byte(raw), &j) != nil || j == nil {
		return raw
	}
	if _, isErr := j["error"]; isErr {
		return raw
	}
	resp := GeminiUnwrap(j)
	if resp == nil {
		return raw
	}
	if cands, ok := resp["candidates"].([]any); !ok || len(cands) == 0 {
		return raw
	}
	st := NewGeminiStreamState(model)
	delta, finish, _ := GeminiDeltaFromResponse(resp, st)

	message := map[string]any{"role": "assistant", "content": ""}
	if s, ok := delta["content"].(string); ok {
		message["content"] = s
	}
	if s, ok := delta["reasoning_content"].(string); ok {
		message["reasoning_content"] = s
	}
	if calls, ok := delta["tool_calls"].([]any); ok {
		clean := make([]any, 0, len(calls))
		for _, raw := range calls {
			tc, _ := raw.(map[string]any)
			if tc == nil {
				continue
			}
			delete(tc, "index")
			clean = append(clean, tc)
		}
		message["tool_calls"] = clean
	}
	if finish == "" {
		if st.SawTool {
			finish = "tool_calls"
		} else {
			finish = "stop"
		}
	}
	obj := map[string]any{
		"id":      st.ID,
		"object":  "chat.completion",
		"created": st.Created,
		"model":   model,
		"choices": []any{map[string]any{
			"index":         0,
			"message":       message,
			"finish_reason": finish,
		}},
	}
	if meta, ok := resp["usageMetadata"].(map[string]any); ok {
		if usage := GeminiUsage(meta); usage != nil {
			obj["usage"] = usage
		}
	}
	b, err := json.Marshal(obj)
	if err != nil {
		return raw
	}
	return string(b)
}

// hasKey map 是否含某键（区分「值为 0」与「键不存在」）
func hasKey(m map[string]any, k string) bool {
	_, ok := m[k]
	return ok
}

var _ = strconv.Itoa
