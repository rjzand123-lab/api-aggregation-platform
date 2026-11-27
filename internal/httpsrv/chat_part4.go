// 本文件由 chat.go 按职责拆分而来（原文件超 200 行硬上限）。
package httpsrv

import (
	"aiapigo/internal/app"
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"strings"
)

// AnthropicToChat Anthropic messages 请求 → chat 形状
func AnthropicToChat(body map[string]any) map[string]any {
	out := map[string]any{}
	if m, ok := body["model"]; ok {
		out["model"] = m
	}
	if b, ok := body["stream"]; ok {
		out["stream"] = b
	}
	if v, ok := body["max_tokens"]; ok {
		out["max_tokens"] = v
	}
	if v, ok := body["temperature"]; ok {
		out["temperature"] = v
	}
	if v, ok := body["top_p"]; ok {
		out["top_p"] = v
	}

	msgs := make([]any, 0, 8)
	// system → system 消息
	if sys := app.AnthropicSystemText(body["system"]); sys != "" {
		msgs = append(msgs, map[string]any{"role": "system", "content": sys})
	}
	if arr, ok := body["messages"].([]any); ok {
		for _, m := range arr {
			mm, ok := m.(map[string]any)
			if !ok {
				continue
			}
			role, _ := mm["role"].(string)
			msgs = append(msgs, map[string]any{
				"role":    role,
				"content": app.AnthropicTextOf(mm["content"]),
			})
		}
	}
	out["messages"] = msgs
	return out
}

// handleCountTokens 已在 server.go 定义，这里复用 app.AnthropicCountTokensResponse

// ---------------------------------------------------------------- 小工具

func intOfMap(m map[string]any, k string) int {
	v, ok := m[k]
	if !ok || v == nil {
		return 0
	}
	switch x := v.(type) {
	case int64:
		return int(x)
	case int:
		return x
	case float64:
		return int(x)
	}
	return 0
}

// WriteJSONRaw 原样输出 JSON 字节
func WriteJSONRaw(w http.ResponseWriter, code int, body []byte) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(code)
	w.Write(body)
}

var (
	_ = bytes.NewReader
	_ = context.Background
)

// splitTypMsg 拆分 "type|message" 形式（内部传递用）
func splitTypMsg(s string) (typ, msg string) {
	if i := strings.Index(s, "|"); i >= 0 {
		return s[:i], s[i+1:]
	}
	return "internal_error", s
}

// countMessages 消息条数
func countMessages(v any) int {
	if arr, ok := v.([]any); ok {
		return len(arr)
	}
	return 0
}

// countTools 工具定义条数
func countTools(v any) int {
	switch t := v.(type) {
	case []any:
		return len(t)
	case map[string]any:
		return len(t)
	}
	return 0
}

// sentChars 实际发往上游的字符数（messages + tools）
func sentChars(body map[string]any) int {
	n := 0
	if arr, ok := body["messages"].([]any); ok {
		for _, m := range arr {
			if mm, ok := m.(map[string]any); ok {
				if s, ok := mm["content"].(string); ok {
					n += len([]rune(s))
				} else if blocks, ok := mm["content"].([]any); ok {
					for _, b := range blocks {
						if bm, ok := b.(map[string]any); ok {
							if t, ok := bm["text"].(string); ok {
								n += len([]rune(t))
							}
						}
					}
				}
			}
		}
	}
	if tools, ok := body["tools"]; ok && tools != nil {
		var b []byte
		var err error
		if b, err = json.Marshal(tools); err == nil {
			n += len([]rune(string(b)))
		}
	}
	return n
}

// applyResponseState 判定并记录本次请求的响应状态（模块 E）
//
// 开关 response_integrity=0（默认）时不落状态列——判定本身不产生开销，
// 但写库是纯诊断成本，默认关掉。
//
// wroteAny 表示是否真的往客户端写出过字节：流式成功但一个字节都没发，
// 说明上游给了空流，属于 empty_no_content（可换号重试）。
//
// usage 用于识别 zero_usage（2026-11-27 新增）：成功且有内容，但上游
// 一个 token 都没报。这类请求计费为 0、状态码却是 200，不单独标记就
// 和正常请求完全无法区分（Trae 大 prompt 场景实测一天 38 条）。
//
// replyHead 是本次回复正文的开头（见 app.StreamOutcome.Head），用于识别
// 「上游把最后一条 user 消息原样抄回来」这种伪成功响应（Trae chat_v3 槽位
// 实测故障，见 internal/app/trae_echo.go）。请求消息取自 reqBody。
func (s *Server) applyResponseState(bag *app.QualityBag, at *app.AttemptResult, stream bool, r *http.Request, wroteAny bool, usage app.Usage, replyHead string, reqBody map[string]any) {
	if bag == nil || at == nil {
		return
	}
	if !s.App.QualityFlag("response_integrity") {
		return
	}
	// 客户端断开：请求上下文已取消且连接不可写
	clientAborted := r.Context().Err() != nil
	// 零用量判定：三个 token 计数全为 0 才算。只看 Total 不够——
	// 部分上游只填 prompt/completion 不填 total（Trae 就是这种），
	// 用 Total==0 会把它误判成「没用量」而实际有。
	zeroUsage := at.OK && usage.Prompt == 0 && usage.Completion == 0 && usage.Cached == 0
	state := s.App.ResponseStateClassify(app.ResponseStateInput{
		OK:                at.OK,
		HTTP:              at.HTTP,
		NoContent:         at.NoContent || (at.OK && !wroteAny),
		Body:              string(at.Body),
		Error:             at.Error,
		Stream:            stream,
		ClientAborted:     clientAborted,
		ZeroUsage:         zeroUsage,
		EchoedUserMessage: at.OK && app.TraeEchoedUserMessage(replyHead, reqMessages(reqBody)),
	})
	bag.State(state)
}

// reqMessages 从请求体里取 messages 列表（判定复读用）
//
// 只读不写，且对形状做防御：body 可能来自不同客户端协议，
// 拿不到就是空切片（判定层据此不做判定）。
func reqMessages(reqBody map[string]any) []any {
	if reqBody == nil {
		return nil
	}
	msgs, _ := reqBody["messages"].([]any)
	return msgs
}

// cooldownErrType 冷却拒绝时的 error.type：必须与 HTTP 状态码语义一致
//
// 线上观察到的矛盾（2026-11-22）：同一处逻辑可能返回 429（上游限流）或
// 503（其他冷却原因），但类型被硬编码成 "no_source_available"。
// 于是出现「HTTP 429 + type=no_source_available」这种自相矛盾的响应，
// 客户端 SDK 多数按 error.type 决定是否退避重试，类型错了就会：
//   - 该退避的不退避（把限流当「配置错误」直接失败）
//   - 该换模型的去重试（把永久性问题当临时限流）
//
// 因此按状态码给出对应类型：429 → rate_limit_exceeded，其余 → no_source_available。
func cooldownErrType(code int) string {
	if code == 429 {
		return "rate_limit_exceeded"
	}
	return "no_source_available"
}
