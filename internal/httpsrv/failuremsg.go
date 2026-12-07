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

// failureLogMessage 组装失败日志文案（含上游业务码与调试原文）
//
// 上游业务码必须进日志：HTTP 200/400 里藏着 4026（上下文超限）、
// 4008（配额用尽）这类真正的失败原因，只记状态码时管理员看到的是
// 「上游返回 HTTP 200」——完全看不出出了什么事。
//
// 上游真实报错原文只在调试开关打开时追加：管理员排查要的正是这段原文，
// 而它对终端用户毫无用处、只会泄露内部细节（因此不进客户端文案）。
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
	if DebugEnabled() {
		if raw := upstreamRawError(at.Body); raw != "" {
			logMsg += "｜上游原文：" + raw
		}
	}
	return logMsg
}

// failureClientMessage 组装返回客户端的脱敏文案
//
// 上游 2xx 但用业务错误信封报失败（Trae 4026 / 豆包 710022004 等）时，
// publicFailMessage 只能按「HTTP 200→改 502」兜底说「服务暂时不可用」，
// 而真实原因往往非常具体（上下文超限该缩短输入、人机验证该去渠道面板）。
// 认出了归一码就改用登记表里那条可操作文案。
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
