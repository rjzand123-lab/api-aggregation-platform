// 会话头观测：记录客户端**实际**发了哪些会话/代理头。
//
// 详细决策记录已移入知识库与提交说明。
package httpsrv

import (
	"aiapigo/internal/app"
	"strings"
)

// sessionHeaderNames 会被会话指纹读取的头（与 sessionHeaders 保持一致）
//
// 单列一份而不是复用 sessionHeaders 的返回：那里只返回**有值**的头，
// 而观测需要知道「哪些头**没有**」——缺失恰恰是最需要看到的信息。
var sessionHeaderNames = []string{
	"X-Session-Id", "X-Conversation-Id", "X-Chat-Id",
	"X-Aiapigo-Session-Id", "X-Gateway-Session-Id",
	"X-Claude-Code-Session-Id", "X-Session-Affinity",
	"Session-Id", "Session_Id", "X-Thread-Id",
}

// sessionHeaderValue 大小写不敏感地取会话头值
func sessionHeaderValue(headers map[string]string, name string) string {
	if v, ok := headers[name]; ok {
		return strings.TrimSpace(v)
	}
	for k, v := range headers {
		if strings.EqualFold(k, name) {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

// sessionHeaderReport 汇总「客户端发了哪些会话头」
//
// 详细决策记录已移入知识库与提交说明。
func sessionHeaderReport(headers map[string]string) string {
	var present, missing []string
	for _, name := range sessionHeaderNames {
		if sessionHeaderValue(headers, name) != "" {
			present = append(present, name)
		} else {
			missing = append(missing, name)
		}
	}
	out := "present=" + strings.Join(present, ",")
	if out == "present=" {
		out = "present=(none)"
	}
	if len(missing) > 0 {
		out += "; missing=" + strings.Join(missing, ",")
	}
	return out
}

// observeSessionHeaders 调试开启时记录一次会话头观测
//
// 详细决策记录已移入知识库与提交说明。
func (s *Server) observeSessionHeaders(headers map[string]string, fingerprint string, sourceID int, requestID string) {
	// 2026-12-19 审查修复：会话头观测由独立开关单独控制，不再要求先开调试总开关
	if !s.App.DebugSessionObserveOn() {
		return
	}
	msg := "会话头观测"
	if fingerprint == "" {
		msg += "：算不出指纹 → 本次不绑定（会随机挑密钥）"
	} else {
		// 只记前 8 位：够用来对照「同一会话是否稳定」，又不构成完整标识
		msg += "：指纹=" + app.TruncRunesEllipsis(fingerprint, 8)
	}
	s.AppendDebugLog(DebugLogEntry{
		RequestID: requestID,
		Level:     "DEBUG",
		Screen:    "session",
		Action:    "session_headers",
		Method:    "POST",
		Path:      "/v1/chat/completions",
		Status:    200,
		Msg:       msg,
		Raw:       sessionHeaderReport(headers) + "; src=" + app.Itoa(sourceID),
	})
}
