// 豆包流式转换器：错误诊断与用量估算（从 doubao_stream.go 拆出，
// 原文件超 240 行死线）。
package app

import "strings"

// SSEError 上游业务错误（STREAM_ERROR 帧）或截断诊断
//
// 返回空串表示正常结束。截断必须报出来：读到 EOF 却没有 SSE_REPLY_END
// 意味着回复不完整，当成成功会让用户拿到半条答案却以为完整。
func (c *DoubaoStreamConverter) SSEError() string {
	if c.errMsg != "" {
		switch c.errCode {
		case 710022004:
			// 人机验证风控：重试只会更严，必须原样上报并提示去网页过滑块
			return "豆包上游触发人机验证风控（710022004）：请到豆包网页完成一次滑块验证后再试。重试会加重风控"
		case 710012001:
			return "豆包会话已失效（710012001）：请重新扫码登录并更新 Cookie"
		case 710020202:
			return "豆包上游拒绝请求（710020202）：会话失效或请求体超过 256KB"
		}
		if c.errCode != 0 {
			return "豆包上游错误 " + Itoa(c.errCode) + "：" + c.errMsg
		}
		return "豆包上游错误：" + c.errMsg
	}
	if !c.sawEnd && (c.chunkText != "" || c.notifyText != "") {
		return "豆包上游流被截断（未收到 SSE_REPLY_END），回复可能不完整"
	}
	return ""
}

// Usage 本地估算的 token 用量
//
// 上游**不返回** prompt_tokens / completion_tokens（实测），只给
// context_window_usage 的分项字节数。这里按字符数粗估，且刻意把
// Prompt 留 0：0 表示「上游没报」而不是「没用量」——预算与限流模块
// 依赖这个区别（见 zero_usage 的说明）。
func (c *DoubaoStreamConverter) Usage() *Usage {
	out := strings.TrimSpace(c.scanner.answer.String())
	if out == "" {
		return nil
	}
	n := doubaoEstimateTokens(out)
	return &Usage{Completion: n, Total: n}
}

// doubaoEstimateTokens 粗估 token 数
//
// 按「ASCII 约 4 字符 1 token、CJK 约 1 字符 1 token」加权。
// 明确是估算：上游不给权威值，而完全不给又会让用量统计出现空洞。
func doubaoEstimateTokens(s string) int {
	var ascii, cjk int
	for _, r := range s {
		if r < 128 {
			ascii++
		} else {
			cjk++
		}
	}
	n := cjk + ascii/4
	if n < 1 {
		n = 1
	}
	return n
}
