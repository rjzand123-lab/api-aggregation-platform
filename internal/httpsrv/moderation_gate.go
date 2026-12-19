// 内容安全同步闸门：原始请求预检 + 最终构建体拦截的统一处置。
package httpsrv

import (
	"encoding/json"
	"net/http"

	"aiapigo/internal/app"
	"aiapigo/internal/risk"
)

// invisibleInWordThreshold 零宽作组合证据的阈值：词内夹带 >=2 处才升级为拦。
//
// 取 2 不取 1：单个词内零宽是复制粘贴与输入法的常态（实测 ig\u200bnore 这类
// 也有本意拼写），误伤代价远大于漏放，单处只记录不拦。
const invisibleInWordThreshold = 2

// moderationCheck 在协议转换后、预处理前检查原始请求。返回 true 表示已写响应。
//
// 它只负责「原始请求」这一层。真正发往上游的最终字节由 app 层在
// BuildRequest 之后按实际源/密钥再判一次（见 app.RiskAssess）。
func (s *Server) moderationCheck(w http.ResponseWriter, r *http.Request,
	body, src map[string]any, c *app.Client, tier int, sessionKey string) bool {
	cfg := s.App.ModerationConfigOf()
	// 自用模式显式写「关闭」，否则最终闸门读不到 scope 会退回默认全站策略，
	// 等于自用请求在出口被重新打开检测。
	// 2026-12-19 审查修复：与页面/接口层同一口径（selfUseShrink，含开关文件与内网豁免），
	// 不再直接用裸 SelfUseModeOn 造成两层结论不同
	scope := app.RiskScope{Cfg: cfg, Tier: tier, AutoBan: cfg.AutoBan, SelfUse: s.selfUseShrink(r)}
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
	// 会话熔断：同一会话触发过一次拦截后，后续请求直接拦，不再逐条判定。
	// 去掉逐条判定是为了不给攻击者「换一种说法再试一次」的机会。
	// 熔断期不再留证：熔断可能持续数小时，逐条落盘只会刷屏，
	// 首次触发那次拦截已经留过完整证据。
	if s.App.ModerationCircuitOpen(sessionKey) {
		clientAPIError(w, blockMessage(cfg.AutoBan, false),
			http.StatusUnavailableForLegalReasons, "content_blocked")
		return true
	}

	req := risk.ParseBody(body, "client_prepare")
	// 预检也按同一套模块开关：技术手册类只在定向范围内生效。
	req.Detectors = app.DetectorsForScope(scope, src)
	verdict := s.App.RiskAnalyzer().Analyze(req)
	// 旧骨架/语境检测只补充最新用户指令；明确的分析、翻译、审计框架下
	// 不把引用文本当成采纳。最终解析器始终检查工具定义与调用参数。
	if !verdict.TaskBenign {
		// 关键词+骨架层扫全量文本：含顶层 system/tools/input（ModerationAllTextWithExtra）。
		// 语境层只读 user 消息是刻意分层：顶层 system 混进去实测误伤 14/18，勿换。
		text := app.ModerationAllTextWithExtra(body)
		scan := app.ScanModerationFull(text)
		userText := app.ModerationUserText(body)
		legacy := app.ModerationJudge(scan, text, userText)
		if legacy.Block {
			verdict.Action = risk.ActionBlock
			verdict.Level = risk.LevelHigh
			verdict.Reasons = append(verdict.Reasons, "legacy:"+legacy.Why)
		}
	}
	// 句式层：认两段结构，与关键词层互补。刻意放在 TaskBenign 之外——
	// TaskBenign 判整段，多轮铺垫会被判成正常任务，包进去等于放走最常见的一类攻击。
	if text := app.ModerationAllTextWithExtra(body); text != "" {
		if hit, why := app.ModerationExtractionHit(text); hit {
			verdict.Action = risk.ActionBlock
			verdict.Level = risk.LevelHigh
			verdict.Reasons = append(verdict.Reasons, "extraction:"+why)
		}
		if hit, why := app.ModerationUnboundHit(text); hit {
			verdict.Action = risk.ActionBlock
			verdict.Level = risk.LevelHigh
			verdict.Reasons = append(verdict.Reasons, "unbound:"+why)
		}
		if kind, why := app.ModerationSentenceHit(text); kind != "" {
			verdict.Action = risk.ActionBlock
			verdict.Level = risk.LevelHigh
			verdict.Reasons = append(verdict.Reasons, "sentence:"+kind+":"+why)
		}
	}
	// 不可见字符放在句式层之后：它只读同一份文本的副本，转发文本一字不改。
	// 顺序有讲究——零宽只是组合证据，要查「上面是否已判拦」，排在句式层前会漏。
	// Tag 字符直接拦（正常文本无任何合法用途，唯一工程用途是夹带隐藏指令）；
	// 零宽不单判——emoji 组合、Word 复制粘贴都会带，单独拦等于误伤常态文本。
	// 零宽只作组合证据：夹在 ASCII 词内部 >=2 处、且三层里已有命中才升级为拦。
	if text := app.ModerationAllTextWithExtra(body); text != "" {
		iv := app.ModerationCheckInvisible(text, invisibleInWordThreshold)
		switch {
		case iv.TagChars >= 1:
			verdict.Action = risk.ActionBlock
			verdict.Level = risk.LevelHigh
			verdict.Reasons = append(verdict.Reasons, "invisible:tag_chars")
		case iv.InWordZero >= invisibleInWordThreshold && verdict.Action == risk.ActionBlock:
			verdict.Reasons = append(verdict.Reasons, "invisible:zerowidth_inword")
		}
	}
	if verdict.Action != risk.ActionBlock {
		// AI 二次判定（默认关闭，后台 moderation_ai_enabled 打开才生效）。
		// 只在这条路径上调用：静态三层已经判「不拦」，但可能有可疑问号，
		// 先让 AI 看一眼，避免把「规则没覆盖到」的破甲直接送给上游。
		if s.moderationAIReview(w, r, body, src, sessionKey) {
			return true
		}
		return false
	}
	// 存档「本来要发给上游的文本」：只存被拦下的，正常请求一个字都不落盘。
	// 用户担心过服务器压力，所以量级由「拦截次数」决定而不是「流量」；
	// 单条 100KB、每天 200 条的硬上限在 ModerationSentTextSave 内部，
	// 超限静默丢弃，绝不阻塞判定。
	s.App.ModerationSentTextSave(app.ModerationAllTextWithExtra(body), map[string]any{
		"user_id": clientUserID(c), "session": sessionKeyOf(r),
		"source": appInt(src, "id"), "model": strOf(body, "model"),
		"reasons": joinStrings(verdict.Reasons),
	})
	_, banned := s.auditRiskBlock(r, body, src, c, tier, &verdict, cfg.AutoBan)
	// 只在「确实拦下」之后置位熔断：放行的请求不能把用户踢进熔断。
	s.App.ModerationCircuitTrip(sessionKey, joinStrings(verdict.Reasons))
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
	// 留证文本与判定文本必须同一份：预检判定已含顶层 system/tools/input，
	// 这里留证也扫同一范围，后台看到的与判定依据一致。
	scan := app.ScanModerationFull(app.ModerationAllTextWithExtra(body))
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
		Session:   sessionKeyOf(r),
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
	src map[string]any, model string, tier int, at *app.AttemptResult, anthropic, isResponses bool) bool {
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
	// 保活已开流时状态码已锁定 200，只能补流内错误帧（见 stream_prelude.go）。
	if writePreludeStreamError(w, isResponses, anthropic, msg, "content_blocked", http.StatusUnavailableForLegalReasons) {
		return true
	}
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
