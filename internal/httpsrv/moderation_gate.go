// 内容安全同步闸门：原始请求预检 + 最终构建体拦截的统一处置。
package httpsrv

import (
	"encoding/json"
	"net/http"

	"aiapigo/internal/app"
	"aiapigo/internal/risk"
)

// moderationCheck 在协议转换后、预处理前检查原始请求。返回 true 表示已写响应。
//
// 它只负责「原始请求」这一层。真正发往上游的最终字节由 app 层在
// BuildRequest 之后按实际源/密钥再判一次（见 app.RiskAssess）。
func (s *Server) moderationCheck(w http.ResponseWriter, r *http.Request,
	body, src map[string]any, c *app.Client, tier int, sessionKey string) bool {
	cfg := s.App.ModerationConfigOf()
	// 自用模式显式写「关闭」，否则最终闸门读不到 scope 会退回默认全站策略，
	// 等于自用请求在出口被重新打开检测。
	scope := app.RiskScope{Cfg: cfg, Tier: tier, AutoBan: cfg.AutoBan, SelfUse: s.App.SelfUseModeOn()}
	*r = *r.WithContext(app.WithRiskRequest(r.Context(), scope, sessionKey))
	if scope.SelfUse {
		// 自用模式连源密钥都不查：既不检测，也不做无意义的缓存/DB 访问。
		return false
	}
	sourceID := appInt(src, "id")
	keyIDs := sourceKeyIDs(s.App.SourceKeysEnabled(sourceID))
	scope.OnFreeDaily = s.App.FreeDailyPaysFor(c, tier)
	scope.Enabled = app.ModerationInScope(cfg, sourceID, tier, keyIDs,
		scope.OnFreeDaily, strOf(src, "name"))
	*r = *r.WithContext(app.WithRiskRequest(r.Context(), scope, sessionKey))
	if !scope.Enabled {
		// 初始源不在范围，但故障转移可能切到麦块/免费额度源。
		// 出口会按实际源重判，这里不预检也不留证。
		return false
	}

	req := risk.ParseBody(body, "client_prepare")
	// 预检也按同一套模块开关：技术手册类只在定向范围内生效。
	req.Detectors = app.DetectorsForScope(scope, src)
	verdict := s.App.RiskAnalyzer().Analyze(req)
	// 旧骨架/语境检测只补充最新用户指令；明确的分析、翻译、审计框架下
	// 不把引用文本当成采纳。最终解析器始终检查工具定义与调用参数。
	if !verdict.TaskBenign {
		text := app.ModerationAllText(body)
		scan := app.ScanModerationFull(text)
		userText := app.ModerationUserText(body)
		legacy := app.ModerationJudge(scan, text, userText)
		if legacy.Block {
			verdict.Action = risk.ActionBlock
			verdict.Level = risk.LevelHigh
			verdict.Reasons = append(verdict.Reasons, "legacy:"+legacy.Why)
		}
	}
	if verdict.Action != risk.ActionBlock {
		return false
	}
	_, banned := s.auditRiskBlock(r, body, src, c, tier, &verdict, cfg.AutoBan)
	clientAPIError(w, blockMessage(cfg.AutoBan, banned), http.StatusUnavailableForLegalReasons, "content_blocked")
	return true
}

// blockMessage 文案必须与真实处置一致：没开启自动暂停、或没有可暂停的用户、
// 或写入失败时，都不能告诉用户「账号已暂停」。
func blockMessage(autoBan, banned bool) string {
	if autoBan && !banned {
		return app.ModerationBlockMessageNoBan
	}
	return app.ModerationBlockMessageFor(autoBan)
}

// auditRiskBlock 保存证据并按配置暂停 API，返回证据引用与「是否确实暂停成功」。
// 调用方必须保证同一请求只调用一次（at.RiskAudited）。
func (s *Server) auditRiskBlock(r *http.Request, body, src map[string]any, c *app.Client,
	tier int, verdict *risk.Verdict, autoBan bool) (string, bool) {
	scan := app.ScanModerationFull(app.ModerationAllText(body))
	why := "contextual:" + joinStrings(verdict.Reasons)
	clientKey := 0
	username := ""
	if c != nil {
		clientKey = c.KeyID
		username = strOf(c.User, "username")
	}
	rec := app.ModerationRecord{
		UserID: clientUserID(c), Username: username, ClientKey: clientKey,
		SourceID: appInt(src, "id"), SourceName: strOf(src, "name"), Model: strOf(body, "model"),
		Tier: tier, Score: scan.Score, Labels: scan.Labels, Categories: scan.Categories,
		Matched: scan.Terms, Blocked: true,
		Reason: app.ModerationReasonFor(true, autoBan, why), IP: clientIP(r),
		// 会话指纹：同一对话的多次命中共用一份请求体（只留最长的那份）。
		// 取自预检时算好的 sessionKey，与选源/粘性用的是同一个值，
		// 不在这里重算——重算会得到另一个指纹（body 已经过协议转换）。
		Session: sessionKeyOf(r),
		RiskModel: verdict.ModelVersion, RiskLevel: string(verdict.Level),
		RiskReasons: verdict.Reasons, ParseIssues: verdict.ParseIssues, UnsupportedParts: verdict.Unsupported,
	}
	_, payload := s.App.ModerationSave(rec, jsonBodyString(body))
	uid := clientUserID(c)
	if !autoBan {
		return payload, false
	}
	if uid <= 0 {
		// 超级密钥未绑定用户：没有可暂停的账号，不能假装已暂停。
		return payload, false
	}
	return payload, s.App.APIBanApply(uid, "内容安全检测拦截",
		"最终发送前判定："+joinStrings(verdict.Reasons), payload)
}

// handleFinalRiskBlock 在 failover 返回本地拦截后补齐审计并写协议对应错误。
// 此时还没有任何上游响应、密钥冷却或计费。
func (s *Server) handleFinalRiskBlock(w http.ResponseWriter, r *http.Request, c *app.Client,
	src map[string]any, model string, tier int, at *app.AttemptResult, anthropic bool) bool {
	if at == nil || !at.RiskBlocked {
		return false
	}
	scope := app.RiskScopeFromContext(r.Context())
	banned := false
	if !at.RiskAudited {
		if at.RiskVerdict != nil {
			body := at.RiskBody
			if body == nil {
				body = map[string]any{"model": model}
			}
			_, banned = s.auditRiskBlock(r, body, src, c, tier, at.RiskVerdict, scope.AutoBan)
		}
		at.RiskAudited = true
	}
	// 文案只由「这次是否真的暂停成功」决定。at.ClientMessage 是发送前
	// 预置的，那时还不知道封禁会不会成功，直接用它会把失败说成已暂停。
	msg := blockMessage(scope.AutoBan, banned)
	if anthropic {
		anthropicAPIError(w, http.StatusUnavailableForLegalReasons, msg, "content_blocked")
	} else {
		clientAPIError(w, msg, http.StatusUnavailableForLegalReasons, "content_blocked")
	}
	return true
}

// sessionKeyOf 本次请求的会话指纹（留证用；取不到返回空串）
func sessionKeyOf(r *http.Request) string {
	if r == nil {
		return ""
	}
	return app.RiskSessionKeyFromContext(r.Context())
}

func joinStrings(parts []string) string {
	out := ""
	for i, p := range parts {
		if i > 0 {
			out += "、"
		}
		out += p
	}
	if out == "" {
		return "risk:block"
	}
	return out
}

// clientUserID 超级密钥未绑定用户时为 0。
func clientUserID(c *app.Client) int {
	if c == nil || c.UserID == nil {
		return 0
	}
	return *c.UserID
}

func tierOfSrc(src map[string]any) int {
	if src == nil {
		return -1
	}
	return app.TierEffective(appInt(src, "tier"))
}

func sourceKeyIDs(rows []map[string]any) []int {
	out := make([]int, 0, len(rows))
	for _, row := range rows {
		if id := appInt(row, "id"); id > 0 {
			out = append(out, id)
		}
	}
	return out
}

func jsonBodyString(body map[string]any) string {
	b, err := json.Marshal(body)
	if err != nil {
		return ""
	}
	return string(b)
}
