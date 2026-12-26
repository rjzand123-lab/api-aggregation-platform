// 数据面请求的前置校验：读体 → 日限额 → 余额门 → 协议归一 → 消息校验。
//
// 从 chat.go 的 handleChat 抽出（原函数 397 行，超 50 行硬上限）。
// 这一阶段全部是「能不能放行」的判断，任一失败都直接回客户端错误并终止请求。
package httpsrv

import (
	"net/http"
	"strings"

	"aiapigo/internal/app"
)

// chatPreflight 前置校验，返回 (请求体, 是否继续)
//
// 返回 false 表示已写出错误响应，调用方应立即 return。
func (s *Server) chatPreflight(w http.ResponseWriter, r *http.Request, c *app.Client, isResponses bool) (map[string]any, bool) {
	body, err := decodeJSONBody(r)
	if err != nil {
		// 413（超限）/ 400（不合法）由 bodyDecode* 收敛，文案固定不外泄内部错误
		apiErr(w, bodyDecodeMsg(err), bodyDecodeCode(err))
		return nil, false
	}
	// 原始入站 body 留给 selectSource 提取会话字段（Responses 转换会丢 conversation_id 等）。
	setRawInboundBody(r, body)

	// 日限额、每分钟限速、余额/额度包门：与 /v1/messages 共用同一套实现。
	if rej := s.v1QuotaGate(r, c); rej != nil {
		clientAPIError(w, rej.Message, rej.Code, rej.Type)
		return nil, false
	}

	// Responses 协议：input/instructions → messages（必须在消息校验之前）
	// 这是之前漏掉的一步：Responses API 用 input 字段，不做转换会直接 400
	if isResponses {
		// 转换不了的输入（input_file 等）必须**明确拒绝**，不能静默丢内容
		// 还照常计费（2026-12-07，审查 06 🟡1）。
		if bad := app.ResponsesUnsupportedParts(body); len(bad) > 0 {
			clientAPIError(w, "/v1/responses 暂不支持这些输入内容块："+strings.Join(bad, "、")+
				"。为避免静默丢弃内容，本次请求已被拒绝；请改用文本/图片输入，或改用 /v1/chat/completions",
				400, "unsupported_parameter")
			return nil, false
		}
		body = app.ResponsesToChatRequest(body)
	}

	// 消息校验（空 messages 有 tools 时自动注入 system，否则 400）
	if msg, code, typ := app.ValidateMessages(body); code != 0 {
		clientAPIError(w, msg, code, typ)
		return nil, false
	}
	return body, true
}
