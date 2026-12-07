// Trae 单账号可用性测试（真实发起一次最小对话）
//
// 与 trae_probe.go 的区别：
//   - trae_probe 拉的是模型目录（只读，不烧额度），只能证明"凭据能读列表"
//   - 本文件真的发一次对话请求，能证明"这个账号现在能不能产出内容"
//
// 为什么要这个：渠道页上「积分有余额」「模型列表能拉到」都不等于可用——
// 账号被上游风控、token 半失效、appId 不配套时，读接口照样 200，
// 只有真跑一次对话才暴露。管理员需要一个按钮直接判定某行账号能不能用。
package app

import (
	"strings"
)

// TraeAccountTestResult 单账号测试结果
//
// 无论成功失败都要填 Reason：前端要把"为什么不可用"直接展示给管理员，
// 只给一个 ✗ 等于没测。
type TraeAccountTestResult struct {
	OK       bool   // 是否成功产出内容
	Model    string // 本次实际用的模型
	Ms       int64  // 耗时（毫秒）
	Reply    string // 成功时：回复内容摘要（截断）
	Reason   string // 失败时：可读原因（含上游错误码）
	ErrCode  string // 上游业务码（有就填，便于对照文档）
	HTTPCode int    // 上游 HTTP 状态码
}

// traeTestClip 截断展示文本（按 rune，避免切坏多字节字符）
func traeTestClip(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "…"
}

// traeTestSnippet 从响应体里取一段可读片段（错误排查用）
//
// 上游错误体可能是 JSON 也可能是纯文本，这里统一压成一行短串，
// 避免把整段 HTML/大 JSON 塞进前端提示。
func traeTestSnippet(b []byte) string {
	s := strings.TrimSpace(string(b))
	if s == "" {
		return "（空响应）"
	}
	s = strings.Join(strings.Fields(s), " ")
	return traeTestClip(s, 200)
}
