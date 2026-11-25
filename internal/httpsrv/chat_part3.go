// 本文件由 chat.go 按职责拆分而来（原文件超 200 行硬上限）。
package httpsrv

import (
	"aiapigo/internal/app"
	"encoding/json"
	"net/http"
	"strings"
)

// handleAnthropicMessages /v1/messages（Anthropic 客户端协议）
func (s *Server) handleAnthropicMessages(w http.ResponseWriter, r *http.Request, c *app.Client) {
	body, err := decodeJSONBody(r)
	if err != nil {
		clientAPIError(w, "请求体必须是合法的 JSON", 400, "invalid_request_error")
		return
	}

	// Anthropic 请求 → chat 形状（内部统一按 chat 处理）
	chatBody := AnthropicToChat(body)

	// 客户端日限额：与 handleChat 口径一致。
	// 此前 Anthropic 端点漏了这一步，同一把密钥走 /v1/messages 可以绕过
	// daily_limit —— 而 /v1/chat/completions 会拦。
	daily := intOfMap(c.Key, "daily_limit")
	if daily > 0 && s.App.ClientUsedToday(c.KeyID) >= daily {
		clientAPIError(w, "已达今日请求上限", 429, "rate_limit_exceeded")
		return
	}
	if daily > 0 {
		s.App.RateHit("client:"+itoa(c.KeyID), s.App.Now().Format("2006-01-02"))
	}

	if gate := s.App.BillingGate(c); gate != nil {
		clientAPIError(w, gate.Message, gate.Code, gate.Type)
		return
	}

	stream := false
	if v, ok := chatBody["stream"].(bool); ok {
		stream = v
	}

	rawModel, _ := chatBody["model"].(string)
	bare, tier := s.App.SplitModelPrefix(rawModel)
	isAuto := bare == "" || strings.EqualFold(bare, "auto")

	var src map[string]any
	model := bare
	if isAuto {
		picked, m := s.App.PickRandomSource(app.SelectCtx{
			KeyType: c.KeyType, UserID: c.UserID, TierMask: &c.EffectiveTierMask, RelayAllowed: c.RelayAllowed, ExtraTierMask: c.ExtraOnlyTierMask(),
		})
		if picked == nil {
			clientAPIError(w, "没有可用的 API 源", 503, "no_source_available")
			return
		}
		src, model = picked, m
		chatBody["model"] = m
	} else {
		picked := s.App.PickSource(bare, app.SelectCtx{
			KeyType: c.KeyType, UserID: c.UserID, TierMask: &c.EffectiveTierMask, RelayAllowed: c.RelayAllowed, ExtraTierMask: c.ExtraOnlyTierMask(),
		})
		if picked == nil {
			clientAPIError(w, "模型 \""+bare+"\" 没有可用的 API 源", 503, "no_source_available")
			return
		}
		src = picked
		chatBody["model"] = bare
	}

	// 模块 C：协议结构校验（与 chat 端点一致）
	protocolRules := s.App.ProtocolValidate(chatBody, nil)
	if len(protocolRules) > 0 {
		if reject := s.App.ProtocolEnforceReject(protocolRules, chatBody["messages"].([]any)); reject != "" {
			writeJSON(w, 400, map[string]any{
				"type":  "error",
				"error": map[string]any{"type": "invalid_tool_call_structure", "message": reject},
			})
			return
		}
	}
	// 模块 D：P3 参数分级拒绝
	if reason := s.App.ParamGuardRejectReason(chatBody, src, model); reason != "" {
		writeJSON(w, 400, map[string]any{
			"type":  "error",
			"error": map[string]any{"type": "unsupported_parameter", "message": reason},
		})
		return
	}

	upBody, thinkReject := s.App.PrepareUpstreamRequestEx(chatBody, src, model, c)
	if thinkReject != "" {
		writeJSON(w, 400, map[string]any{
			"type": "error",
			"error": map[string]any{
				"type":    "invalid_request_error",
				"message": thinkReject,
			},
		})
		return
	}
	// Anthropic 端点同样传会话头：SessionFingerprint 读的是 chat 形状的
	// body（这里 upBody 已是 chat 形状，因为入口处做过 AnthropicToChat）。
	res := s.App.ProxyWithFailover(r.Context(), src, upBody, stream, model, c, tier, isAuto,
		sessionHeaders(r))
	if res.Result == nil || !res.Result.OK {
		code := 502
		// 与 handleChat 同口径：对外只给脱敏文案，内部诊断只落日志。
		// 这里原先直接把 res.Result.Error（含源名/密钥/上游真名）返回给
		// Anthropic 客户端，属于同一处信息泄露。
		msg := "上游请求失败，请稍后重试"
		if res.Result != nil {
			if res.Result.HTTP >= 400 {
				code = res.Result.HTTP
			}
			if res.Result.ClientMessage != "" {
				msg = res.Result.ClientMessage
			}
		}
		if res.Result != nil && res.Result.Error != "" {
			s.logFailure(res, c, model, stream, code, res.Result.Error, res.Result.Body, qualityMeta{})
		}
		writeJSON(w, code, map[string]any{
			"type":  "error",
			"error": map[string]any{"type": "upstream_error", "message": msg},
		})
		return
	}
	at := res.Result
	if stream && at.StreamBody != nil {
		flusher, _ := w.(http.Flusher)
		app.PipeStreamRep(w, flusher, at.StreamBody, false, true,
			strings.ToLower(strOf(res.Source, "protocol")), model, s.App.RepCfgFor(c.Key))
		at.StreamBody.Close()
		return
	}
	// 非流式：chat → anthropic 形状
	var up map[string]any
	if err := json.Unmarshal(at.Body, &up); err != nil {
		WriteJSONRaw(w, at.HTTP, at.Body)
		return
	}
	out, _ := json.Marshal(app.ChatToAnthropicResponse(up))
	WriteJSONRaw(w, http.StatusOK, out)
}
