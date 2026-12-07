// ⚠ 待删（2026-12-07，审查 06 🔴4 处理方式 A「明确不支持」）：本文件的响应侧
// 转换器目前**全仓零调用方**，因为 proto=kiro 的源已在选源阶段被跳过、
// 入口返回 501（见 response_proto.go 的 ResponseSideUnsupported）。
// 保留仅为将来真实现响应侧转换时复用；统一清理由负责人处理，勿单独删除。
//
// Kiro AWS Event Stream 帧解析（protocol=kiro 专用，对应 PHP common/kiro-eventstream.php）。
//
// 帧格式（大端）：
//
//	4B totalLen | 4B headersLen | 4B preludeCRC | headers | payload | 4B messageCRC
//
// header 项：1B nameLen | name | 1B type(7=string) | 2B valueLen | value
//
// 只做「字节帧 → 归一事件」，不涉及 OpenAI 形状（转换见 kiro_stream.go）。
// 容错：不校验 CRC（只读不验签）；半帧返回 null 由调用方留到下一块；
// 长度字段异常返回 ok=false，调用方终止并上报，避免按错误长度无限等待。
//
// 事件类型：assistantResponseEvent（正文）、toolUseEvent（工具，分 name/input/stop
// 多帧）、messageMetadataEvent（收尾）；流内异常由 :message-type=exception 表示。
package app

import (
	"encoding/binary"
	"encoding/json"
)

// KiroFrameMax 单帧上限 16MiB，超出的长度字段视为损坏
const KiroFrameMax = 16777216

// KiroFrame 解析出的一帧
type KiroFrame struct {
	Headers map[string]string
	Payload []byte
	Next    int
}

// KiroParseFrame 解析一帧
//
// 返回 nil = 数据不足（半帧，等下一块）；
// ok=false + reason 表示长度字段异常，调用方应终止解析。
func KiroParseFrame(buf []byte, off int) (ok bool, frame *KiroFrame, reason string) {
	if len(buf)-off < 12 {
		return false, nil, ""
	}
	total := int(binary.BigEndian.Uint32(buf[off : off+4]))
	headersLen := int(binary.BigEndian.Uint32(buf[off+4 : off+8]))

	if total < 16 || total > KiroFrameMax || headersLen < 0 || headersLen > total-16 {
		return false, nil, "bad_length"
	}
	if len(buf)-off < total {
		return false, nil, "" // 半帧
	}
	payloadLen := total - 12 - headersLen - 4
	payload := []byte{}
	if payloadLen > 0 {
		payload = buf[off+12+headersLen : off+12+headersLen+payloadLen]
	}
	return true, &KiroFrame{
		Headers: kiroParseHeaders(buf[off+12 : off+12+headersLen]),
		Payload: payload,
		Next:    off + total,
	}, ""
}

// kiroParseHeaders 解析 header 块；只取字符串类型（type=7），其它类型跳过
func kiroParseHeaders(raw []byte) map[string]string {
	out := map[string]string{}
	p := 0
	n := len(raw)
	for p < n {
		if p >= n {
			break
		}
		nameLen := int(raw[p])
		p++
		if nameLen == 0 || p+nameLen+3 > n {
			break
		}
		name := string(raw[p : p+nameLen])
		p += nameLen
		if p >= n {
			break
		}
		typ := int(raw[p])
		p++
		if p+2 > n {
			break
		}
		vlen := int(binary.BigEndian.Uint16(raw[p : p+2]))
		p += 2
		if p+vlen > n {
			break
		}
		val := string(raw[p : p+vlen])
		p += vlen
		if typ == 7 {
			out[name] = val
		}
	}
	return out
}

// KiroEventType 归一事件类型
type KiroEventType int

const (
	KiroEventText KiroEventType = iota
	KiroEventTool
	KiroEventMeta
	KiroEventError
	KiroEventIgnore
)

// KiroEvent 归一事件
type KiroEvent struct {
	Type    KiroEventType
	Content string         // text
	Data    map[string]any // tool
	Message string         // error
}

// KiroFrameEvent 一帧 → 归一事件：text / tool / meta / error / ignore
func KiroFrameEvent(frame *KiroFrame) KiroEvent {
	h := frame.Headers
	msgType := h[":message-type"]
	if msgType == "exception" || msgType == "error" {
		var doc map[string]any
		json.Unmarshal(frame.Payload, &doc)
		name := h[":exception-type"]
		if name == "" {
			name = h[":error-code"]
		}
		if name == "" {
			name = "unknown"
		}
		msg := ""
		if doc != nil {
			msg = strOf(doc, "message")
			if msg == "" {
				msg = strOf(doc, "Message")
			}
		}
		e := "Kiro 上游异常 " + name
		if msg != "" {
			e += "：" + truncateString(msg, 200)
		}
		return KiroEvent{Type: KiroEventError, Message: e}
	}
	ev := h[":event-type"]
	var doc map[string]any
	if json.Unmarshal(frame.Payload, &doc) != nil {
		return KiroEvent{Type: KiroEventIgnore}
	}
	switch ev {
	case "assistantResponseEvent":
		content := strOf(doc, "content")
		if content == "" {
			return KiroEvent{Type: KiroEventIgnore}
		}
		return KiroEvent{Type: KiroEventText, Content: content}
	case "toolUseEvent":
		return KiroEvent{Type: KiroEventTool, Data: doc}
	case "messageMetadataEvent":
		return KiroEvent{Type: KiroEventMeta}
	}
	return KiroEvent{Type: KiroEventIgnore}
}
