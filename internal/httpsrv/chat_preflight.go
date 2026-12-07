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

	// 客户端日限额
	daily := intOfMap(c.Key, "daily_limit")
	if daily > 0 && s.App.ClientUsedToday(c.KeyID) >= daily {
		clientAPIError(w, "已达今日请求上限", 429, "rate_limit_exceeded")
		return nil, false
	}
	// 日限额计数：检查通过后立即 +1。
	//
	// 此前这里**只检查不计数**：ClientUsedToday 读的是 rate_counters 里
	// `ckey='client:<id>'` 的行，而请求链路上没有任何地方写入这条计数
	// （RateHit 只在用户端动作节流 ThrottleFail 里调用，与 API 请求无关）。
	// 于是计数器恒为 0，daily_limit 设成任何值都不生效 —— 形同虚设。
	// 实测库中 client:* 计数器为 0 条，证实该缺陷。
	if daily > 0 {
		s.App.RateHit("client:"+app.Itoa(c.KeyID), s.App.Now().Format("2006-01-02"))
	}

	// 每分钟限速（主动限流，保护本站）。
	//
	// 与上游限流应对是两回事：那套是「上游嫌我们快，换账号重试」，
	// 目的是让用户能调通；这里是「我们嫌用户快，直接拒绝」，目的是
	// 保护本站不被脚本刷爆。两套并存，互不替代。
	//
	// 账号 + IP 双维度，用同一套等级阈值（需求方口径）：单密钥刷爆会被
	// 账号维度拦住，多开密钥绕过会被 IP 维度拦住。
	if sec := s.App.RPMExceeded(c, app.ResolveClientIP(r.Header, r.RemoteAddr, s.App, nil)); sec > 0 {
		clientAPIError(w, rpmRejectMessage(s.App, c, sec), 429, "rpm_limit_exceeded")
		return nil, false
	}

	// 余额拦截门
	if gate := s.App.BillingGate(c); gate != nil {
		clientAPIError(w, gate.Message, gate.Code, gate.Type)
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
