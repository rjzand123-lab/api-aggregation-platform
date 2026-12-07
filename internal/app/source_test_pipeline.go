// 管理端「单行可用性测试」的统一入口（普通源的密钥行 + 反代渠道的账号行）。
//
// 为什么要有这个文件（2026-11-26 重做）：
//
// 此前「测试」按钮另开了一条手工搭的迷你管线（BuildRequest + ForwardOnce）。
// 它与线上真实转发在五个地方分叉，每一处分叉都在管理端表现为「千奇百怪的 bug」：
//
//	① 绕过 sendAndRepair —— 字段兼容修复（PreStripKnownFields / 400 降级 /
//	   思考形态纠偏）全不生效 → 线上能通、测试报 400
//	② 没注入 _key_id —— WorkBuddy / Kiro / Qoder / Qwen 的 token 续期回写失效
//	③ 不抢密钥独占租约 —— 测试与线上请求并发打同一账号，撞上游限制被误判
//	④ 响应解析只认 OpenAI 形状 —— Anthropic 的 content[] 与反代的恒 SSE 都被判失败
//	⑤ 反代路由硬编码成 Trae —— 其余 6 个协议点测试只会回「Trae 凭据不完整」
//
// 现在统一收敛到线上同一条腿（attempt → sendAndRepair → BuildRequest → ForwardOnce），
// 测试与真实请求的差别被压缩到「只发一次最小对话、不换源、不换密钥」这一点。
//
// 明确的副作用边界（与线上真实请求的**故意差异**，改前务必确认）：
//   - 只测指定那一把密钥，失败不自动换下一把（否则测不出这行本身坏没坏）
//   - 不写冷却、不动会话绑定——测试不该改变线上路由状态
//   - 写 request_logs（is_admin_test=1，client_key_id=NULL），并按费率记录 cost，
//     但**不从任何用户钱包扣款**（测试是管理员行为，账不能记到用户头上）
//
// 关联：failover_attempt_part2.go（sendAndRepair）、failover_part5.go（attempt 唯一出口）、
// internal/httpsrv/admin-source-test.go 与 adminrelay-trae-test.go（路由层调用方）。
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

	// Usage 本次真实消耗的 token（计入 request_logs，并据此记 cost）
	Usage Usage
	// Cost 按该源费率算出的金额（元）。只写日志，不从用户钱包扣。
	Cost float64
	// LogID 写入的 request_logs.id（0 = 未落日志）
	LogID int64
}

// TestSourceKey 用「指定密钥 + 指定模型」真实测一次对话
//
// 参数说明：
//
//	src      源记录（已保存的整行；内存态新源的临时记录也可）
//	sk       该行的密钥行（可为 nil：内存态新源尚未入库，没有 source_keys.id）
//	keyPlain 该行输入框里的明文凭据（未保存的新行也能测，不落库不记日志）
//	model    要测的模型（空 = 回退该源 models 里的第一个非 * 模型）
//
// 与旧实现的区别：不再自己拼 BuildRequest + ForwardOnce，而是走 attempt
// （唯一真正发往上游的出口），因此自动获得字段预剥离、_key_id 注入、
// 400 降级重试与租约互斥。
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
		"model":      SourceMapModel(src, model),
		"messages":   []any{map[string]any{"role": "user", "content": "你好"}},
		"max_tokens": 256,
	}

	at := a.AttemptOnce(context.Background(), src, sk, keyPlain, body, false)
	res.MS = int64(at.Duration.Milliseconds())
	res.HTTPCode = at.HTTP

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
		res.Reason = "上游拒绝：" + msg
		if res.ErrCode != "" {
			res.Reason += "（code " + res.ErrCode + "）"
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
	if text == "" {
		text = "（模型返回了工具调用，无正文）"
	}
	res.Reply = TruncRunesEllipsis(text, 120)
	return res
}
