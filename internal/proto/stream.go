// 统一流式帧与适配器接口：StreamFrame 及入站/上游适配器契约。
package proto

import (
	"io"
	"net/http"
)

// FrameType 统一流式帧类型
type FrameType string

const (
	FrameStart         FrameType = "start"
	FrameDelta         FrameType = "delta"
	FrameThinkingDelta FrameType = "thinking_delta"
	FrameToolCallDelta FrameType = "tool_call_delta"
	FrameUsage         FrameType = "usage"
	FrameStop          FrameType = "stop"
	FrameError         FrameType = "error"
	FramePing          FrameType = "ping"
)

// StreamFrame 跨协议统一帧
type StreamFrame struct {
	Type       FrameType
	Text       string
	ToolCallID string
	ToolName   string
	ArgsDelta  string
	Usage      *Usage
	StopReason StopReason
	Err        *Error
}

// StreamAdapter 上层帧与客户端/上游帧之间的编解码
type StreamAdapter interface {
	// Decode 把上游原始帧（标准 SSE 或私有帧）解析为 StreamFrame
	Decode(raw []byte) ([]StreamFrame, error)
	// Encode 把 StreamFrame 编码为客户端协议帧
	Encode(w io.Writer, f StreamFrame) error
}

// InboundAdapter 入站协议适配器（客户端 → 统一结构 → 客户端帧）
type InboundAdapter interface {
	Protocol() string
	Parse(body map[string]any) (*Request, error) // 含 Raw 保存
	Encode(resp *Response, raw map[string]any) (map[string]any, error)
	EncodeStream(w io.Writer, flusher http.Flusher, frames <-chan StreamFrame) error
	EncodeError(e *Error) (status int, body map[string]any)
}

// HeaderKV 上游请求头键值
type HeaderKV struct {
	Name  string
	Value string
}

// UpstreamRequest 上游 HTTP 请求描述
type UpstreamRequest struct {
	URL     string
	Headers []HeaderKV
	Payload []byte
}

// UpstreamAdapter 上游协议适配器（统一请求 → 上游请求 → 上游响应归一化）
type UpstreamAdapter interface {
	Protocol() string
	Build(req *Request, src map[string]any, key string) (*UpstreamRequest, error)
	NormalizeNonStream(body []byte, model string) []byte // 取代 NormalizeNonStream switch
	StreamAdapter() StreamAdapter                        // 标准 SSE 用通用实现
}
