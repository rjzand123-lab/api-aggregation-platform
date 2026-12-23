// 失败路径的两条文案：日志用的完整诊断、客户端用的脱敏指引。
//
// 从 chat_write.go 拆出（那里拆完后仍超 200 行目标线）。
// 这两段是「日志详细、对外脱敏」这条边界的具体实现，与三条输出路径
// （失败/流式/非流式）的调度职责无关，单独成文件更便于核对边界有没有被破坏。
package httpsrv

import (
	"strings"

	"aiapigo/internal/app"
)

// failureLogMessage 组装失败日志文案（含上游业务码与上游原文）。
// 上游业务码必须进日志：HTTP 200/400 里可能藏着 4026/4008 等真正原因。
// 上游原文始终追加、不受调试开关控制；只进日志，不进客户端文案。
func failureLogMessage(at *app.AttemptResult, code int) string {
	logMsg := at.Error
	if logMsg == "" {
		logMsg = strings.TrimSpace(string(at.Body))
	}
	if logMsg == "" {
		logMsg = "上游返回 HTTP " + app.Itoa(code)
	}
	if at.UpstreamCode != "" {
		logMsg = "上游业务码 " + at.UpstreamCode + "：" + logMsg
	}
	if raw := upstreamRawError(at.Body); raw != "" {
		logMsg += "｜上游原文：" + raw
	}
	return logMsg
}

// failureClientMessage 组装返回客户端的脱敏文案。
// 上游 2xx 业务错误信封可按归一码改用登记表里可操作的提示，
// 否则优先 ClientMessage，最后兜底「上游请求失败，请稍后重试」。
func failureClientMessage(at *app.AttemptResult, model string) string {
	if at.HTTP >= 200 && at.HTTP < 300 && at.UpstreamCodeNorm != "" {
		if hint := errDocHint(at.UpstreamCodeNorm); hint != "" {
			return "模型 " + model + " " + hint
		}
	}
	if at.ClientMessage != "" {
		return at.ClientMessage
	}
	return "上游请求失败，请稍后重试"
}
