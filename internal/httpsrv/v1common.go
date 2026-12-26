// 三个数据面入口（chat/completions、responses、messages）共用的准入与预处理。
//
// 协议适配层只负责解析请求、转换协议、按自己的格式输出错误和响应；
// 限速、日限额、余额门、选源、参数校验、上下文闸门都集中在这里，
// 避免改一个入口还要同步改另外两个。
package httpsrv

import (
	"net/http"

	"aiapigo/internal/app"
)

// v1Reject 协议无关的拒绝结果，由各入口翻译成 OpenAI / Anthropic 错误体。
type v1Reject struct {
	Code    int
	Message string
	Type    string
}

// v1QuotaGate 客户端日限额 + 并发上限 + 每分钟限速(RPM/TPM) + 余额/额度包门。
// 并发名额由 v1ConcurrencyGate 占用、handleV1 defer 统一释放；详见 p7-security.md §4.2。
func (s *Server) v1QuotaGate(r *http.Request, c *app.Client) *v1Reject {
	daily := intOfMap(c.Key, "daily_limit")
	if daily > 0 && s.App.ClientUsedToday(c.KeyID) >= daily {
		return &v1Reject{Code: 429, Message: "已达今日请求上限", Type: "rate_limit_exceeded"}
	}
	if daily > 0 {
		s.App.RateHit("client:"+app.Itoa(c.KeyID), s.App.Now().Format("2006-01-02"))
	}
	// 第 6 步：并发上限（在 RPM 之前——并发洪峰不该把 RPM 桶也打满）
	if rej := s.v1ConcurrencyGate(r, c); rej != nil {
		return rej
	}
	// 第 7 步：RPM → TPM（两条限流独立计数，任一超限即拒）
	if sec := s.App.RPMExceeded(c, app.ResolveClientIP(r.Header, r.RemoteAddr, s.App, nil)); sec > 0 {
		return &v1Reject{Code: 429, Message: rpmRejectMessage(s.App, c, sec), Type: "rpm_limit_exceeded"}
	}
	if rej := s.v1TPMGate(c); rej != nil {
		return rej
	}
	if gate := s.App.BillingGate(c); gate != nil {
		return &v1Reject{Code: gate.Code, Message: gate.Message, Type: gate.Type}
	}
	return nil
}

// v1SelectCtx 构造选源上下文，三个入口共用同一份字段。
func (s *Server) v1SelectCtx(c *app.Client) app.SelectCtx {
	return app.SelectCtx{
		KeyType: c.KeyType, UserID: c.UserID, TierMask: &c.EffectiveTierMask,
		RelayAllowed: c.RelayAllowed, ExtraTierMask: c.ExtraOnlyTierMask(),
	}
}

// v1PickAutoSource 随机选源并在同源内换模型。
func (s *Server) v1PickAutoSource(c *app.Client) (map[string]any, string) {
	return s.App.PickRandomSource(s.v1SelectCtx(c))
}

// v1PickSource 按模型名（可带档位前缀）选源。
func (s *Server) v1PickSource(c *app.Client, model string, tier *int) map[string]any {
	ctx := s.v1SelectCtx(c)
	ctx.TierHint = tier
	return s.App.PickSource(model, ctx)
}

// v1SelectAuto auto 模式选源，失败返回结构化拒绝。
func (s *Server) v1SelectAuto(c *app.Client) (map[string]any, string, *v1Reject) {
	picked, m := s.v1PickAutoSource(c)
	if picked == nil {
		return nil, "", &v1Reject{Code: 503, Message: "没有可用的 API 源（可能全部禁用或已限流）", Type: "no_source_available"}
	}
	return picked, m, nil
}

// v1SelectDirect 普通模型选源，失败返回结构化拒绝。
func (s *Server) v1SelectDirect(c *app.Client, bare string, tier *int) (map[string]any, string, *v1Reject) {
	picked := s.v1PickSource(c, bare, tier)
	if picked == nil {
		return nil, "", &v1Reject{
			Code: 503, Type: "no_source_available",
			Message: "模型 \"" + bare + "\" 没有可用的 API 源（不存在、已禁用或已限流）",
		}
	}
	return picked, bare, nil
}

// v1Prepared 一次请求预处理后的产物。
type v1Prepared struct {
	UpBody map[string]any
	Bag    *app.QualityBag
	Meta   qualityMeta
}

// v1Prepare 协议校验 → 参数分级拒绝 → 采样校验 → 上游预处理 → 输出封顶 → 上下文闸门。
func (s *Server) v1Prepare(body, src map[string]any, model string, c *app.Client) (*v1Prepared, *v1Reject) {
	bag := s.App.NewQualityBag()

	protocolRules := s.App.ProtocolValidate(body, nil)
	if len(protocolRules) > 0 {
		bag.Set(map[string]any{"protocol_findings": app.FormatProtocolFindings(protocolRules)})
		msgs, _ := body["messages"].([]any)
		if reject := s.App.ProtocolEnforceReject(protocolRules, msgs); reject != "" {
			return nil, &v1Reject{Code: 400, Message: reject, Type: "invalid_tool_call_structure"}
		}
	}
	if reason := s.App.ParamGuardRejectReason(body, src, model); reason != "" {
		return nil, &v1Reject{Code: 400, Message: reason, Type: "unsupported_parameter"}
	}
	if reason := app.ValidateSamplingParams(body); reason != "" {
		return nil, &v1Reject{Code: 400, Message: reason, Type: "invalid_sampling_parameter"}
	}
	upBody, thinkReject := s.App.PrepareUpstreamRequestEx(body, src, model, c)
	if thinkReject != "" {
		return nil, &v1Reject{Code: 400, Message: thinkReject, Type: "thinking_not_supported"}
	}
	if limit, from := s.App.ClampMaxOutput(upBody, src, model); limit > 0 {
		bag.Set(map[string]any{"max_output_clamped": limit, "max_output_source": from})
	}
	promptChars := sentChars(upBody)

	// 本站分级上下文闸门（免费 256K / 付费 500K），三条入口同一口径。
	if rej := s.App.CtxGateReject(upBody, s.App.CtxGateForClient(c)); rej != "" {
		return nil, &v1Reject{Code: 400, Message: rej, Type: "context_budget_exceeded"}
	}
	res := s.App.CtxApply(upBody, src, model, c.Key)
	if res.Reject != "" {
		return nil, &v1Reject{Code: 400, Message: res.Reject, Type: "context_budget_exceeded"}
	}
	upBody = res.Body
	meta := buildQualityMeta(upBody, promptChars, res.TrimApplied, res.TrimmedCount)
	// 阶段 5 诊断：估算值 / 思考参数 / 上下文预算与裁剪摘要（仅记录，不改请求语义）
	s.fillContextDiag(body, upBody, src, model, c, &meta, res)
	return &v1Prepared{
		UpBody: upBody,
		Bag:    bag,
		Meta:   meta,
	}, nil
}
