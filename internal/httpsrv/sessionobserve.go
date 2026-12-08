// 会话头观测：记录客户端**实际**发了哪些会话/代理头。
//
// 为什么需要它（2026-11-28）：
//
//	会话粘性要认出「同一段对话」，靠的是客户端发 X-Session-Id 之类的头，
//	或退回内容指纹。但「客户端到底发不发这些头」此前完全不可观测——
//	管理员只能猜「我的 agent 框架应该发了吧」，猜错了就是子代理每轮
//	随机换账号，而且没有任何日志能证明是哪一环没生效。
//
//	HTTP 是单向的：服务端没法「问」客户端要标识。能做的是**观测并留证**，
//	让配置决策建立在真实数据上，而不是猜。
//
// 设计：
//   - 只在调试开启时写（RuntimeDebugOn），避免生产环境刷盘
//   - 只记「头名 → 是否出现」，**不记值**：会话 id 属于客户端隐私，
//     落盘会变成敏感信息（见 crypto-conventions 的落盘面要求）
//   - 额外记一条「指纹是否算得出来」+ 指纹前缀，用于判断粘性会不会生效
//
// 关联：sessionHeaders（chat_part5.go）、app.SessionFingerprint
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
}

// sessionHeaderReport 汇总「客户端发了哪些会话头」
//
// 返回形如 "present=X-Session-Id; missing=X-Conversation-Id,X-Chat-Id"
// 的紧凑字符串，直接放进调试日志的 raw 字段。
//
// 不返回值本身：会话 id 是客户端隐私，且排查「有没有发」不需要看到内容。
func sessionHeaderReport(headers map[string]string) string {
	var present, missing []string
	for _, name := range sessionHeaderNames {
		if strings.TrimSpace(headers[name]) != "" {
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
// fingerprint 传 app.SessionFingerprint 的结果（空串表示算不出来 → 不会绑定）。
// 只在「粘性/独占对该源生效」时才需要观测，调用方负责判断。
//
// ## 为什么要单独的开关（2026-12-08）
//
// 需求方原话：「每一次都是一堆那个会话头指纹之类的东西显示出来」。
// 这类观测是**每次调用都写一条**，而真正的错误是偶发的——两者混在一个
// 列表里，错误被淹没，看的人只会觉得「面板里全是噪音」。
//
// 所以它降级为独立开关 debug_session：默认关，排查「会话粘性没生效」时
// 才临时打开。调试总开关仍然控制 4xx/5xx 与 panic 这些**真错误**的落盘。
func (s *Server) observeSessionHeaders(headers map[string]string, fingerprint string, sourceID int) {
	if !s.App.RuntimeDebugOn() {
		return
	}
	// 会话头观测是高频噪声（每次调用一条），必须单独开关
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
		Level:  "DEBUG",
		Screen: "session",
		Action: "session_headers",
		Method: "POST",
		Path:   "/v1/chat/completions",
		Status: 200,
		Msg:    msg,
		Raw:    sessionHeaderReport(headers) + "; src=" + app.Itoa(sourceID),
	})
}
