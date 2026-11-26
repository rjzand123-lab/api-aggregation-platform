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
	"encoding/json"
	"strings"
	"time"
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

// TraeTestAccount 用指定模型真实测一次对话
//
// model 为空时返回明确错误（前端负责从勾选列表挑一个传进来）。
// 这里不自己挑模型：挑哪个由管理员勾选决定，服务端替他猜会让人困惑。
func (a *App) TraeTestAccount(cred map[string]any, model string) TraeAccountTestResult {
	res := TraeAccountTestResult{Model: strings.TrimSpace(model)}
	if res.Model == "" {
		res.Reason = "未指定模型：请先在模型列表里勾选至少一个模型"
		return res
	}
	if msg := TraeCredentialError(cred); msg != "" {
		res.Reason = msg
		return res
	}
	// 凭据完整性：TraeParseCredential 已拦一道，但调用方可能直接构造 map，
	// 这里再判一次——否则空 token 会一路走到发请求，错误信息反而更难懂。
	if strings.TrimSpace(strOf(cred, "token")) == "" {
		res.Reason = "凭据缺少 token：请重新扫码登录或上传 storage.json"
		return res
	}

	// 最小对话：一句话、限制输出长度，尽量少烧额度
	body := map[string]any{
		"model": res.Model,
		"messages": []any{
			map[string]any{"role": "user", "content": "你好"},
		},
		"max_tokens": 16,
	}
	req, err := a.TraeBuildRequest(nil, cred, body, true)
	if err != nil {
		res.Reason = "构造请求失败：" + err.Error()
		return res
	}

	started := time.Now()
	up := a.probeHTTP("POST", req.URL, req.Headers, req.Payload, 60*time.Second)
	res.Ms = time.Since(started).Milliseconds()
	if up.Err != nil {
		res.Reason = "请求失败：" + up.Err.Error()
		return res
	}
	res.HTTPCode = up.HTTP
	if up.HTTP != 200 {
		res.Reason = "上游返回 HTTP " + itoa(up.HTTP) + "：" + traeTestSnippet(up.Body)
		return res
	}

	// 上游恒为 SSE：聚合成非流式再判定，复用既有聚合逻辑（含错误帧识别）
	agg := TraeCompletionFromSSE(string(up.Body), res.Model)
	var parsed map[string]any
	if json.Unmarshal(agg, &parsed) != nil {
		res.Reason = "响应无法解析：" + traeTestSnippet(up.Body)
		return res
	}

	// 聚合层把上游 event:error 转成 {"error":{...}}，这里优先识别
	if e, ok := parsed["error"].(map[string]any); ok {
		res.ErrCode = strOf(e, "code")
		msg := strOf(e, "message")
		if msg == "" {
			msg = strOf(e, "type")
		}
		res.Reason = "上游拒绝：" + msg
		if res.ErrCode != "" {
			res.Reason += "（code " + res.ErrCode + "）"
		}
		return res
	}

	choices, _ := parsed["choices"].([]any)
	if len(choices) == 0 {
		res.Reason = "上游没有返回任何结果（可能被风控或额度耗尽）"
		return res
	}
	choice, _ := choices[0].(map[string]any)
	msg, _ := choice["message"].(map[string]any)
	text := strings.TrimSpace(strOf(msg, "content"))

	// 有内容或有工具调用都算通过：纯工具调用型的模型本来就不出正文
	hasTool := false
	if tcs, ok := msg["tool_calls"].([]any); ok && len(tcs) > 0 {
		hasTool = true
	}
	if text == "" && !hasTool {
		res.Reason = "上游返回了空内容（账号可能被限流或该模型不可用）"
		return res
	}
	res.OK = true
	if text == "" {
		text = "（模型返回了工具调用，无正文）"
	}
	res.Reply = traeTestClip(text, 120)
	return res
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
