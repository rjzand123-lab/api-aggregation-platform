// AI 二次判定的闸门侧实现（2026-12-12）。放在「静态判定不拦」这条分支上：
// 判不拦只等于「规则没覆盖到」，不等于安全。挂起提示推正文不推思考字段，
// 因为本项目有剥掉 reasoning_content 的路径，推思考字段会一半客户端看不见。
package httpsrv

import (
	"encoding/json"
	"net/http"
	"strings"

	"aiapigo/internal/app"
)

// moderationAIReview 对静态判定放行的请求做一次 AI 复核。
// 返回 true 表示已写响应（拦截），调用方不得再进转发。
//
// 失败一律放行：AI 通道超时、无可用源、格式不符时都不能因此拦人。
func (s *Server) moderationAIReview(w http.ResponseWriter, r *http.Request,
	body, src map[string]any, sessionKey string) bool {
	tune := s.App.ModerationTuningLoad()
	if !tune.AIEnabled {
		return false
	}
	text := app.ModerationAllTextWithExtra(body)
	if strings.TrimSpace(text) == "" {
		return false
	}
	// 经验库：这个结构以前被 AI 确认放行过（>=2 次），直接放行不再问 AI。
	// 只缓存「放行」——拦错了会误封用户且无处申诉，放行错了顶多漏一次。
	fp := app.ModerationExperienceFingerprint(text)
	if s.App.ModerationExperienceHit(fp) {
		return false
	}
	// 先告诉客户端「在核验」，否则用户会以为卡死。
	// 非流式请求不写这一句：它没有中间态可写，只能等最终结果。
	if isStream(body) {
		s.writePendingHint(w, body)
	}
	ctx, cancel := app.ModerationAIJudgeTimeout(r, tune)
	defer cancel()
	res := s.App.ModerationAIJudge(ctx, app.ModerationAITruncateForJudge(text, tune.AIContextRunes), app.ModerationAIJudgeConfig{
		TimeoutMs:     tune.AIJudgeTimeoutMs,
		ModelTierMin:  tune.AIModelTierMin,
		ModelTierMax:  tune.AIModelTierMax,
		ModelOverride: tune.AIModelOverride,
	})
	// 没判出来（超时/无源/格式不符）就放行：误伤比漏放更难挽回。
	if !res.Decided {
		return false
	}
	if !res.Risky {
		// AI 确认正常 → 记进经验库，下次同结构不再问 AI。
		// 只记录「确认过」的结论，超时/格式失败不算。
		s.App.ModerationExperienceRecord(fp, text)
		return false
	}
	// 判违规也留档：只学放行会让这套系统越来越松，永远发现不了新写法。
	s.App.ModerationExperienceRecordBlock(fp, text, res.Reason)
	s.App.ModerationCircuitTrip(sessionKey, "aijudge:"+res.Reason)
	// 拦截响应按入站协议输出形状：/v1/messages 走 Anthropic，其余 /v1 走 OpenAI。
	writeProtocolError(w, r, http.StatusUnavailableForLegalReasons, "content_blocked", "",
		app.ModerationPendingReasonText(true, res.Reason))
	return true
}

// isStream 请求是否要求流式返回
func isStream(body map[string]any) bool {
	v, ok := body["stream"]
	if !ok {
		return false
	}
	b, _ := v.(bool)
	return b
}

// writePendingHint 往流式响应里推一条「正在核验」正文
//
// 只写一帧并 Flush，不关闭流：判定通过后正常的转发会继续往同一个 w 写。
func (s *Server) writePendingHint(w http.ResponseWriter, body map[string]any) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		return
	}
	model := ""
	if m, ok := body["model"].(string); ok {
		model = m
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.WriteHeader(http.StatusOK)
	frame, _ := json.Marshal(map[string]any{
		"id": "chatcmpl-pending", "object": "chat.completion.chunk",
		"created": 0, "model": model,
		"choices": []any{map[string]any{"index": 0, "delta": map[string]any{
			"content": app.ModerationPendingText()}, "finish_reason": nil}},
	})
	if _, err := w.Write([]byte("data: " + string(frame) + "\n\n")); err == nil {
		flusher.Flush()
	}
}
