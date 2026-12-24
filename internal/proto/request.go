// 统一请求结构：Request/Message/ContentPart/ToolCall/ToolResult 与角色/片段类型常量。
package proto

import "encoding/json"

// Role 会话角色（system/developer/user/assistant/tool）
type Role string

const (
	RoleSystem    Role = "system"
	RoleDeveloper Role = "developer"
	RoleUser      Role = "user"
	RoleAssistant Role = "assistant"
	RoleTool      Role = "tool"
)

// Valid 报告角色是否为合法值
func (r Role) Valid() bool {
	switch r {
	case RoleSystem, RoleDeveloper, RoleUser, RoleAssistant, RoleTool:
		return true
	}
	return false
}

// PartType 内容片段类型
type PartType string

const (
	PartText       PartType = "text"
	PartImage      PartType = "image"
	PartAudio      PartType = "audio"
	PartVideo      PartType = "video"
	PartFile       PartType = "file"
	PartToolCall   PartType = "tool_call"
	PartToolResult PartType = "tool_result"
	PartThinking   PartType = "thinking"
)

// Valid 报告片段类型是否为合法值
func (t PartType) Valid() bool {
	switch t {
	case PartText, PartImage, PartAudio, PartVideo, PartFile, PartToolCall, PartToolResult, PartThinking:
		return true
	}
	return false
}

// MediaRef 多模态引用：URL 或 base64 引用，不复制大块数据
type MediaRef struct {
	URL      string // 远程地址，二选一
	Data     string // base64 数据，二选一
	MIME     string // 媒体类型
	Filename string // 文件名（file 片段）
}

// ToolCall 工具调用（Arguments 保持原始 JSON 字符串）
type ToolCall struct {
	ID        string
	Name      string
	Arguments json.RawMessage
}

// ToolResult 工具结果
type ToolResult struct {
	CallID  string
	Content []ContentPart
	IsError bool
}

// ContentPart 一条内容片段（按 Type 取对应字段）
type ContentPart struct {
	Type     PartType
	Text     string
	Media    *MediaRef
	ToolCall *ToolCall
	ToolRes  *ToolResult
	Thinking string
}

// Message 一条会话消息
type Message struct {
	Role    Role
	Parts   []ContentPart
	Refusal string // 拒绝标记
	Name    string
}

// ToolDef 工具定义
type ToolDef struct {
	Name        string
	Description string
	Schema      json.RawMessage // JSON Schema 原文
}

// ToolChoice 工具选择策略（auto/none/required/指定工具）
type ToolChoice struct {
	Mode string // auto/none/required/named
	Name string // Mode=named 时的工具名
}

// ResponseFormat 响应格式约束（text/json_object/json_schema）
type ResponseFormat struct {
	Type   string         // text/json_object/json_schema
	Name   string         // json_schema 名称
	Schema map[string]any // json_schema 定义
	Strict bool
}

// Reasoning 推理强度（阶段 5 使用）
type Reasoning struct {
	Effort string // low/medium/high 等
	Budget int    // token 预算（0 表示未指定）
}

// Request 统一内部请求
type Request struct {
	RequestID   string
	Protocol    string // 入站协议规范名
	Model       string // 公共模型名（原始）
	Stream      bool
	Messages    []Message
	Tools       []ToolDef
	ToolChoice  *ToolChoice
	ResponseFmt *ResponseFormat // json_object / json_schema / text
	MaxTokens   *int
	Temperature *float64
	TopP        *float64
	Stop        []string
	System      []ContentPart // 系统/开发者消息统一位置
	Reasoning   *Reasoning    // 预留阶段 5
	Metadata    map[string]string
	Raw         map[string]any // 原始请求（保留，用于诊断与上游透传）
	Unknown     map[string]any // 本结构不认识但客户端发送的字段（禁止静默丢弃）
}
