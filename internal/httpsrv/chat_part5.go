// 本文件由 chat.go 按职责拆分而来（原文件超 200 行硬上限）。
package httpsrv

import (
	"net/http"
	"strings"
)

// sessionHeaders 提取会话相关的请求头（供 app.SessionFingerprint 使用）
//
// 只取白名单头，不把整个 header 表传下去：一是没必要（指纹只用这几个），
// 二是避免把 Authorization 之类的敏感头带进下游缓存键的计算路径。
//
// 分两组，语义不同：
//
//	会话标识（决定「哪一段对话」）
//	  X-Session-Id / X-Conversation-Id / X-Chat-Id
//
//	代理层级（决定「主代理还是子代理」）
//	  X-Parent-Session-Id  子代理声明自己的父会话（最可靠，直接给出归属）
//	  X-Agent-Id           代理实例标识（同一个父会话下多个子代理各不同）
//	  X-Agent-Role         角色提示（main / sub / subagent…）
//
// 为什么代理层级要单独一组而不是塞进会话标识：主代理与子代理必须**稳定地
// 用同一个账号**（见 app.SessionFingerprint 的说明），但又不能与主代理的
// 绑定互相覆盖。所以它们的指纹要「可归并」而不是「可区分」——归并规则在
// app.SessionFingerprint 里，这里只负责原样收集。
func sessionHeaders(r *http.Request) map[string]string {
	names := []string{
		"X-Session-Id", "X-Conversation-Id", "X-Chat-Id",
		"X-Parent-Session-Id", "X-Agent-Id", "X-Agent-Role",
	}
	out := make(map[string]string, len(names))
	for _, k := range names {
		if v := strings.TrimSpace(r.Header.Get(k)); v != "" {
			out[k] = v
		}
	}
	return out
}
