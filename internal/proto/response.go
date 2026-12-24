// 统一响应结构：Response/Choice/Usage 与停止原因常量。
package proto

// StopReason 统一停止原因
type StopReason string

const (
	StopReasonStop          StopReason = "stop"
	StopReasonLength        StopReason = "length"
	StopReasonToolCall      StopReason = "tool_call"
	StopReasonContentFilter StopReason = "content_filter"
	StopReasonError         StopReason = "error"
)

// Choice 一个候选回复
type Choice struct {
	Index        int
	Message      Message
	FinishReason string
}

// Usage token 用量（Raw 保留上游原始 usage，禁止丢弃）
type Usage struct {
	InputTokens      int
	OutputTokens     int
	CacheReadTokens  int
	CacheWriteTokens int
	ReasoningTokens  int
	Raw              map[string]any
}

// Response 统一内部响应
type Response struct {
	ID         string
	Model      string
	Choices    []Choice
	Usage      Usage
	StopReason StopReason
	Raw        map[string]any
}
