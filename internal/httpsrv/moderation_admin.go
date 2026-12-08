// 内容安全检测的后台接口（2026-12-08）。
//
// 三个路由：
//
//	moderation_settings  读配置 + 概览（只读）
//	moderation_set       保存配置
//	moderation_records   读最近的违规记录（只读）
//
// ## 为什么配置是「作用域 + 开关」而不是一张大表单
//
// 需求方要求「检测范围可覆盖全站，也可细化到某个级别的某个源的某个
// 账号/密钥」。这正好是三个正交维度：
//
//	level      全站 / 指定源 / 指定源的指定档位
//	source_ids 源白名单
//	key_ids    上游账号白名单（进一步收窄）
//
// 再加两个独立开关：命中后是否自动封禁、基线（免费日额度 + 麦块）是否
// 常开。所以配置是 6 个 settings 键，不是一个嵌套结构——settings 表就是
// 键值表，嵌套结构要序列化进去，改一个字段就得整体重写，且人工排查时
// 看不出一行一个配置。
package httpsrv

import (
	"net/http"

	"aiapigo/internal/app"
)

// adminModeration adminSettingsExt 的 moderation_* 分支
func (s *Server) adminModeration(w http.ResponseWriter, r *http.Request, route string) {
	if route == "moderation_records" {
		apiOK(w, map[string]any{
			"records": s.App.ModerationLogTail(200),
			"stats":   s.App.ModerationStats(),
		})
		return
	}
	if route == "moderation_rules" {
		// 规则清单（只读）：需求方要能看见「到底在查什么」。
		// 一并给出阈值，否则光看权重无法判断「多少分才拦」。
		apiOK(w, map[string]any{
			"rules":       app.ModerationRulesForAdmin(),
			"thresholds":  app.ModerationThresholds(),
			"categories":  app.ModerationCategoryNames(),
			"rule_count":  app.ModerationRuleCount(),
		})
		return
	}
	if route == "moderation_selftest" {
		s.moderationSelfTest(w, r)
		return
	}
	if route == "moderation_set" {
		s.moderationSet(w, r)
		return
	}
	s.moderationSettings(w)
}

// moderationSettings 读配置（moderation_settings 路由）
func (s *Server) moderationSettings(w http.ResponseWriter) {
	cfg := s.App.ModerationConfigOf()
	apiOK(w, map[string]any{
		"level":      cfg.Level,
		"source_ids": idList(cfg.SourceIDs),
		"tier_mask":  cfg.TierMask,
		"key_ids":    idList(cfg.KeyIDs),
		"auto_ban":   app.BoolInt(cfg.AutoBan),
		"baseline":   app.BoolInt(cfg.Baseline),
		// 规则条数：管理员据此判断「到底在查什么」，不用去翻代码
		"rule_count": app.ModerationRuleCount(),
		// 违规封禁的退款违约金比例（政策 A：未用余额扣 20% 后退回）
		"refund_violation_pct": s.App.RefundViolationPct(),
		"categories":   app.ModerationCategoryNames(),
		"stats":        s.App.ModerationStats(),
		"block_message": app.ModerationBlockMessage,
	})
}

// idList map[int]bool → 升序 int 数组（前端渲染成逗号串）
func idList(m map[int]bool) []int {
	out := make([]int, 0, len(m))
	for id := range m {
		out = append(out, id)
	}
	// 手写插入排序：量级最多几十个 id，没必要引 sort
	for i := 1; i < len(out); i++ {
		for j := i; j > 0 && out[j] < out[j-1]; j-- {
			out[j], out[j-1] = out[j-1], out[j]
		}
	}
	return out
}

// moderationSet 保存配置（moderation_set 路由）
func (s *Server) moderationSet(w http.ResponseWriter, r *http.Request) {
	body, err := decodeJSONBody(r)
	if err != nil {
		apiErr(w, "请求体必须是合法的 JSON", 400)
		return
	}
	// level 必须显式给：缺字段时按 0（关闭全站检测）落库，那是一次
	// 静默的「把检测关掉」，比报错危险得多。
	level, hasLevel := toIntOK(body["level"])
	if !hasLevel {
		apiErr(w, "缺少 level", 400)
		return
	}
	if level < app.ModLevelOff || level > app.ModLevelSourceTier {
		apiErr(w, "level 必须是 0~3", 400)
		return
	}
	save := func(key, val string) bool {
		if err := s.App.SettingPut(key, val); err != nil {
			apiErr(w, "保存失败", 500)
			return false
		}
		return true
	}
	if !save(app.SettingModerationLevel, app.Itoa(level)) {
		return
	}
	if !save(app.SettingModerationSourceIDs, normalizeIDCSV(strOf(body, "source_ids"))) {
		return
	}
	if !save(app.SettingModerationKeyIDs, normalizeIDCSV(strOf(body, "key_ids"))) {
		return
	}
	tierMask, _ := toIntOK(body["tier_mask"])
	if tierMask < 0 || tierMask > 15 {
		apiErr(w, "tier_mask 必须是 0~15", 400)
		return
	}
	if !save(app.SettingModerationTierMask, app.Itoa(tierMask)) {
		return
	}
	if !save(app.SettingModerationAutoBan, app.Itoa(app.BoolInt(app.BoolToIntVal(body["auto_ban"]) == 1))) {
		return
	}
	if !save(app.SettingModerationBaseline, app.Itoa(app.BoolInt(app.BoolToIntVal(body["baseline"]) == 1))) {
		return
	}
	// 违约金比例：钳在 0~30。上限 30 是硬约束——超过这个量级就落入
	// 《民法典》第 585 条「过分高于损失」的高风险区（见 refund_violation.go）。
	if v, ok := toIntOK(body["refund_violation_pct"]); ok {
		if v < 0 || v > 30 {
			apiErr(w, "违约金比例必须在 0~30 之间", 400)
			return
		}
		if !save(app.SettingRefundViolationPct, app.Itoa(v)) {
			return
		}
	}
	apiOK(w, map[string]any{"message": "已保存"})
}

// moderationSelfTest 拿一段文本试检测（moderation_selftest 路由）
//
// ## 为什么要有这个入口
//
// 需求方原话：「我害怕你的规则不够完善啊，真的很害怕」。这份担心只能靠
// **拿真实的话去试**来回答，不能靠读词表猜。管理员把见过的越狱/违法话术
// 粘进来，立刻看到命中哪几条、各多少分、最终是放行还是拦截；
// 没命中就说明词表缺这个说法——直接就知道该补什么。
//
// 只读语义：不落盘、不计分、不影响任何用户，纯粹是把 ScanModeration 的结果
// 摊开。所以它登记为 ro 路由（GET 也可以），但仍然要求管理员会话。
func (s *Server) moderationSelfTest(w http.ResponseWriter, r *http.Request) {
	body, err := decodeJSONBody(r)
	if err != nil {
		// 也允许把文本放在 query 上（方便直接拼链接分享一个样本）
		body = map[string]any{"text": r.URL.Query().Get("text")}
	}
	text := strOf(body, "text")
	if len(text) > 20000 {
		text = text[:20000]
	}
	apiOK(w, app.ModerationSelfTest(text))
}

// toIntOK 解析整数（缺字段/非数字返回 false，与 appInt 的「静默取 0」区分开）
func toIntOK(v any) (int, bool) {
	switch x := v.(type) {
	case float64:
		return int(x), true
	case int:
		return x, true
	case string:
		n := 0
		ok := false
		for _, c := range x {
			if c < '0' || c > '9' {
				return 0, false
			}
			n = n*10 + int(c-'0')
			ok = true
		}
		return n, ok
	}
	return 0, false
}

// normalizeIDCSV 把 "1,2, 3，4" 归一成 "1,2,3,4"（去重、只留正整数）
//
// 为什么要归一：管理员手填的串会带空格/全角逗号，甚至重复。原样存进去
// 会让 parseIntSet 每次解析都做同样的清理，而「存进去什么」与「实际生效
// 什么」不一致，排查时看库里的值会以为配置没生效。
func normalizeIDCSV(raw string) string {
	seen := map[int]bool{}
	out := []int{}
	for _, part := range splitAnyRaw(raw) {
		n := 0
		ok := false
		for _, c := range part {
			if c < '0' || c > '9' {
				ok = false
				break
			}
			n = n*10 + int(c-'0')
			ok = true
		}
		if !ok || n <= 0 || seen[n] {
			continue
		}
		seen[n] = true
		out = append(out, n)
	}
	s := ""
	for i, n := range out {
		if i > 0 {
			s += ","
		}
		s += app.Itoa(n)
	}
	return s
}

// splitAnyRaw 按逗号/空白切分（含全角逗号）
func splitAnyRaw(s string) []string {
	out := []string{}
	cur := ""
	flush := func() {
		if cur != "" {
			out = append(out, cur)
			cur = ""
		}
	}
	for _, c := range s {
		switch c {
		case ',', '，', ' ', '\t', '\r', '\n', '、':
			flush()
		default:
			cur += string(c)
		}
	}
	flush()
	return out
}
