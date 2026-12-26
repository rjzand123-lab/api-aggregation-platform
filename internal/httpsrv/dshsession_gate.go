// dsh 会话头闸门的 HTTP 响应封装。
//
// 两个数据面入口（chat/completions 与 messages）的错误响应格式不同：
// OpenAI 系走 clientAPIError，Anthropic 走 anthropicAPIError。
// 判定逻辑只有一份（app.NeedSessionID），这里只负责「按入口格式报错」。
package httpsrv

import (
	"net/http"

	"aiapigo/internal/app"
)

// dshSessionRejectMsg 拒绝时给用户的可操作指引（区分未发送 / 未接收到）
const dshSessionRejectMsg = "本次请求来自 dsh 客户端，但平台未接收到会话 ID：" +
	"可能是客户端未发送，或发送的会话 ID 不在平台支持的字段里。" +
	"支持的会话头：X-Session-Id、X-Conversation-Id、X-Chat-Id、X-Claude-Code-Session-Id、" +
	"X-Session-Affinity、Session-Id、X-Aiapigo-Session-Id、X-Gateway-Session-Id、X-Thread-Id；" +
	"支持的请求体字段：session_id、session-id、conversation_id、thread_id、chat_id、conversation.id、" +
	"Anthropic metadata.session_id / metadata.user_id 会话段、previous_response_id。" +
	"无法把同一段对话固定在同一把上游密钥上，请任选其一：" +
	"① 在客户端请求头加 X-Session-Id（同一段对话保持不变）；" +
	"② 按「接入指南 → 会话粘性」安装一行命令的小插件；" +
	"③ 到「密钥」页把该密钥的「接受随机分配账号」打开，接受同对话可能在多账号间切换；" +
	"④ 在密钥设置开启「平台生成会话 ID」（客户端未传时由平台按首条消息+时间生成；" +
	"风险提示：每轮都会生成新会话 ID，可能导致会话串/绘画串，因为上游接续依赖会话 ID）。"

// dshSessionRequired 本次请求是否应被拦截；true 表示已写出响应，调用方必须 return。
//
// openAI=true 用 OpenAI 错误体（/v1/chat/completions、/v1/responses），
// false 用 Anthropic 错误体（/v1/messages）。
func (s *Server) dshSessionRequired(w http.ResponseWriter, r *http.Request, src map[string]any, c *app.Client, sess app.SessionIdentity, openAI bool) bool {
	if !s.App.NeedSessionIDForSourceSess(src, r.UserAgent(), c.Key, sess) {
		return false
	}
	if openAI {
		clientAPIError(w, dshSessionRejectMsg, 400, app.CodeDSHSessionRequired)
	} else {
		anthropicAPIError(w, 400, dshSessionRejectMsg, app.CodeDSHSessionRequired)
	}
	return true
}
