// 管理端单行可用性测试入口：走线上同一条 attempt 出口，只发一次最小对话，不改线上路由状态。
// 只测指定密钥、不自动换号；测试日志写 is_admin_test=1，不扣用户钱包。详见知识库相关卡片。
package app

import (
	"context"
	"encoding/json"
	"strings"
)

// SourceTestResult 一次单行测试的结论（两种弹窗共用）
//
// 无论成功失败都必须填 Reason：前端要把「为什么不可用」直接展示给管理员，
// 只给一个 ✗ 等于没测。
type SourceTestResult struct {
	OK       bool   // 是否成功产出内容
	Model    string // 本次实际用的模型（源内名，未映射）
	MS       int64  // 耗时（毫秒）
	Reply    string // 成功时：回复摘要（按 rune 截断）
	Reason   string // 失败时：可读原因（含上游错误码/HTTP 状态）
	ErrCode  string // 上游业务码（有就填）
	HTTPCode int    // 上游 HTTP 状态码
	// RawBody 上游原始响应体（完整，仅管理端测试结果展示；用户端不返回）
	RawBody string

	// Usage 本次真实消耗的 token（计入 request_logs，并据此记 cost）
	Usage Usage
	// Cost 按该源费率算出的金额（元）。只写日志，不从用户钱包扣。
	Cost float64
	// LogID 写入的 request_logs.id（0 = 未落日志）
	LogID int64
}

// TestSourceKey 用指定密钥和模型真实测一次对话，复用线上 attempt 出口；空模型取源内首个非 * 模型。
func (a *App) TestSourceKey(src, sk map[string]any, keyPlain, model string) SourceTestResult {
	res := SourceTestResult{}
	keyPlain = strings.TrimSpace(keyPlain)
	if keyPlain == "" {
		res.Reason = "该行还没有填写上游凭据"
		return res
	}
	if src == nil {
		res.Reason = "源信息缺失，无法测试"
		return res
	}

	// 模型：优先用传入的，否则退回源的第一个模型（与线上选源口径一致：跳过 "*"）
	model = strings.TrimSpace(model)
	if model == "" {
		for _, m := range jsonStrings(strOf(src, "models")) {
			if m != "*" && m != "" {
				model = m
				break
			}
		}
	}
	if model == "" {
		res.Reason = "该源没有配置模型列表：请先添加模型再测试"
		return res
	}
	res.Model = model

	// 最小对话：一句话、限制输出长度，尽量少烧额度。
	// max_tokens 不能取太小（旧实现写死 16）：推理模型会把 16 个 token 全用在
	// 思考上，正文为空会被误判成「账号不可用」。256 足以产出可见正文。
	body := map[string]any{
		"model":      a.UpstreamModelFor(src, model),
		"messages":   []any{map[string]any{"role": "user", "content": "你好"}},
		"max_tokens": 256,
	}

	at := a.AttemptOnce(context.Background(), src, sk, keyPlain, body, false)
	res.MS = int64(at.Duration.Milliseconds())
	res.HTTPCode = at.HTTP
	res.RawBody = string(at.Body)

	if at.Error != "" {
		res.Reason = "请求失败：" + at.Error
		return res
	}
	if at.HTTP < 200 || at.HTTP >= 300 {
		msg := "上游 HTTP " + Itoa(at.HTTP)
		if d := sourceTestSnippet(at.Body); d != "" {
			msg += "：" + d
		}
		res.Reason = msg
		return res
	}

	// 响应归一：部分反代上游**恒为 SSE**（即使要非流式），必须先聚合再判定，
	// 否则会把私有事件流当「响应不是 JSON」。归一函数与线上输出路径同一份实现。
	norm := a.NormalizeNonStream(at.Body, strOf(src, "protocol"), model)

	var parsed map[string]any
	if json.Unmarshal(norm, &parsed) != nil {
		res.Reason = "响应无法解析：" + sourceTestSnippet(norm)
		return res
	}

	// usage / 计费：有 usage 就按源费率算金额（只写日志，不扣用户钱包）
	if up, ok := parsed["usage"]; ok {
		res.Usage = ExtractUsageTokens(up)
		res.Cost = a.BillingCostOnly(intOf(src, "id"), model, res.Usage)
	}

	// 有的上游用 HTTP 200 + error 体表示失败
	if e, ok := parsed["error"].(map[string]any); ok {
		res.ErrCode = strOf(e, "code")
		msg := strOf(e, "message")
		if msg == "" {
			msg = strOf(e, "type")
		}
		if UpstreamRateLimitSignal([]byte(msg)) || NormalizeUpstreamCode(res.ErrCode) == CodeUpstreamRateLimit {
			res.Reason = "上游限流（管理员单次测试，不切换账号；请稍后重试）：" + msg
			res.HTTPCode = 429
		} else {
			res.Reason = "上游拒绝：" + msg
			if res.ErrCode != "" {
				res.Reason += "（code " + res.ErrCode + "）"
			}
		}
		return res
	}

	// 正文提取：OpenAI（choices[0].message.content）与 Anthropic
	// （content:[{type:"text",text:...}]）两种形状都要认——旧实现只认前者，
	// Anthropic 源永远判「上游没有返回任何结果」。
	text, hasTool := extractTestBody(parsed)
	if text == "" && !hasTool {
		res.Reason = "上游返回了空内容（该凭据可能被限流或无权使用此模型）"
		return res
	}
	res.OK = true
	// 成功响应体不返回给管理端展示，raw_body 只保留失败时的上游原文
	res.RawBody = ""
	if text == "" {
		text = "（模型返回了工具调用，无正文）"
	}
	res.Reply = TruncRunesEllipsis(text, 120)
	return res
}
