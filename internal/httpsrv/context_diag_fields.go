// 阶段 5 上下文/思考诊断字段采集：预处理后把估算值、思考参数与预算/裁剪摘要
// 填入 qualityMeta，随后随 LogRequest 落 request_logs 的诊断列（缺列自动省略）。
//
// 只做只读计算与序列化，不改请求体、不改上游语义。
package httpsrv

import (
	"encoding/json"
	"strings"

	"aiapigo/internal/app"
)

// fillContextDiag 采集估算、思考参数、预算与裁剪诊断（失败只忽略，不影响请求）
func (s *Server) fillContextDiag(raw, upBody, src map[string]any, model string, c *app.Client, meta *qualityMeta, res app.CtxApplyResult) {
	if meta == nil || s == nil || s.App == nil {
		return
	}
	// 1) Token 估算（写 est_* 列，不写真实 prompt_tokens）
	msgs, _ := upBody["messages"].([]any)
	sys, _ := upBody["system"].(string)
	est := app.EstimateTokens(app.EstimateInput{
		Model: model, Messages: msgs, Tools: upBody["tools"], System: sys,
	})
	if est.Total > 0 {
		meta.EstPromptTokens = int(est.Total)
		meta.EstEstimatorID = est.EstimatorID
	}

	// 2) 思考参数解析与降级（只读诊断；实际下发仍由既有预处理链路完成）
	var key map[string]any
	if c != nil {
		key = c.Key
	}
	caps := s.App.ThinkingCaps(src, model)
	thinkingBudget := 0
	if res.Budget != nil {
		thinkingBudget = res.Budget.ThinkingBudget
	}
	policy := s.App.ThinkingPolicyFor(src, app.ParseKeyCompat(key), thinkingBudget)
	spec := app.ParseThinkingSpec(raw, policy, caps)
	if b, err := json.Marshal(spec); err == nil {
		meta.ThinkingSpecJSON = string(b)
	}
	if _, dg, _ := app.RenderThinking(spec, caps); dg.Active {
		meta.ThinkingDowngrade = dg.Code
	} else if code := downgradeCodeFromNote(spec.DowngradeNote); code != "" {
		meta.ThinkingDowngrade = code
	}

	// 3) 上下文预算与裁剪摘要
	if res.Budget != nil {
		if b, err := json.Marshal(res.Budget); err == nil {
			meta.ContextBudgetJSON = string(b)
		}
	}
	if res.TrimInfo != nil {
		if b, err := json.Marshal(res.TrimInfo); err == nil {
			meta.ContextTrimJSON = string(b)
		}
	}
}

// downgradeCodeFromNote 从降级说明里提取降级码（说明里以「（code）」形式带出）
func downgradeCodeFromNote(note string) string {
	if strings.TrimSpace(note) == "" {
		return ""
	}
	for _, code := range []string{
		app.DowngradeEffortClamped, app.DowngradeThinkingUnsupported,
		app.DowngradeBudgetClamped, app.DowngradePolicyDenied,
		app.DowngradeCapUnknown, app.DowngradeThinkingDrop,
	} {
		if strings.Contains(note, code) {
			return code
		}
	}
	return app.DowngradeThinkingDrop
}
