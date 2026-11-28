// 本文件由 chat.go 按职责拆分而来（原文件超 200 行硬上限）。
package httpsrv

import (
	"net/http"
	"strings"
)

// sessionHeaders 提取会话相关的请求头（供 app.SessionFingerprint 使用）
//
// 只取三个白名单头，不把整个 header 表传下去：一是没必要（指纹只用这几个），
// 二是避免把 Authorization 之类的敏感头带进下游缓存键的计算路径。
func sessionHeaders(r *http.Request) map[string]string {
	out := make(map[string]string, 3)
	for _, k := range []string{"X-Session-Id", "X-Conversation-Id", "X-Chat-Id"} {
		if v := strings.TrimSpace(r.Header.Get(k)); v != "" {
			out[k] = v
		}
	}
	return out
}
